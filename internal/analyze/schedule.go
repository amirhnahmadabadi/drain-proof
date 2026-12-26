package analyze

import (
	"fmt"
	"sort"

	"github.com/amirhnahmadabadi/drain-proof/internal/model"
)

type placement struct {
	pod    model.Pod
	node   string
	reason string
}

func checkPlacement(snap model.Snapshot, moving []model.Pod, draining map[string]struct{}) ([]Finding, []placement) {
	nodes := candidateNodes(snap.Nodes, draining)
	usage := currentUsage(snap.Pods, draining)
	placed := podsStaying(snap.Pods, draining)

	sort.Slice(moving, func(i, j int) bool { return moving[i].Key() < moving[j].Key() })

	var findings []Finding
	var placements []placement
	for _, pod := range moving {
		node, reasons := fitPod(pod, nodes, usage, placed, snap)
		if node == "" {
			findings = append(findings, Finding{
				Severity: SeverityBlock,
				Code:     "NO_SCHEDULE_CANDIDATE",
				Object:   "Pod/" + pod.Key(),
				Message:  "Replacement for pod " + pod.Key() + " has no node that satisfies its scheduling constraints.",
				Evidence: reasons,
			})
			continue
		}
		usage[node] = addResources(usage[node], pod.Requests)
		placed = append(placed, placedPod{pod: pod, node: node})
		placements = append(placements, placement{pod: pod, node: node})
	}
	return findings, placements
}

func candidateNodes(nodes []model.Node, draining map[string]struct{}) []model.Node {
	var out []model.Node
	for _, node := range nodes {
		if _, hit := draining[node.Name]; hit {
			continue
		}
		if !node.Ready || node.Unschedulable {
			continue
		}
		out = append(out, node)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func currentUsage(pods []model.Pod, draining map[string]struct{}) map[string]model.Resources {
	usage := map[string]model.Resources{}
	for _, pod := range pods {
		if pod.Node == "" || terminal(pod) {
			continue
		}
		if _, hit := draining[pod.Node]; hit {
			continue
		}
		usage[pod.Node] = addResources(usage[pod.Node], pod.Requests)
	}
	return usage
}

type placedPod struct {
	pod  model.Pod
	node string
}

func podsStaying(pods []model.Pod, draining map[string]struct{}) []placedPod {
	var out []placedPod
	for _, pod := range pods {
		if pod.Node == "" || terminal(pod) {
			continue
		}
		if _, hit := draining[pod.Node]; hit {
			continue
		}
		out = append(out, placedPod{pod: pod, node: pod.Node})
	}
	return out
}

func fitPod(pod model.Pod, nodes []model.Node, usage map[string]model.Resources, placed []placedPod, snap model.Snapshot) (string, []string) {
	var reasons []string
	var best string
	var bestFree int64 = -1
	for _, node := range nodes {
		if reason := rejectNode(pod, node, usage[node.Name], placed, snap); reason != "" {
			reasons = append(reasons, node.Name+": "+reason)
			continue
		}
		free := node.Allocatable.MemoryBytes - usage[node.Name].MemoryBytes
		if best == "" || free > bestFree {
			best = node.Name
			bestFree = free
		}
	}
	if len(nodes) == 0 {
		reasons = append(reasons, "no ready schedulable node remains outside the drain set")
	}
	return best, reasons
}

func rejectNode(pod model.Pod, node model.Node, used model.Resources, placed []placedPod, snap model.Snapshot) string {
	if !nodeSelectorMatches(pod.NodeSelector, node.Labels) {
		return "nodeSelector does not match"
	}
	ok, err := nodeAffinityMatches(pod.NodeAffinity, node)
	if err != nil {
		return "node affinity is invalid: " + err.Error()
	}
	if !ok {
		return "required node affinity does not match"
	}
	for _, taint := range node.Taints {
		if !tolerates(taint, pod.Tolerations) {
			return fmt.Sprintf("untolerated taint %s=%s:%s", taint.Key, taint.Value, taint.Effect)
		}
	}
	if reason := volumeReject(pod, node, snap); reason != "" {
		return reason
	}
	if !fits(node.Allocatable, used, pod.Requests) {
		return "insufficient requested CPU, memory, or ephemeral storage"
	}
	if reason := antiAffinityReject(pod, node, placed, snap); reason != "" {
		return reason
	}
	if reason := affinityReject(pod, node, placed, snap); reason != "" {
		return reason
	}
	if reason := spreadReject(pod, node, placed, snap); reason != "" {
		return reason
	}
	return ""
}

func volumeReject(pod model.Pod, node model.Node, snap model.Snapshot) string {
	for _, vol := range pod.Volumes {
		if vol.ClaimName == "" {
			continue
		}
		pvc, ok := findPVC(snap.PVCs, pod.Namespace, vol.ClaimName)
		if !ok {
			return "persistent volume claim " + vol.ClaimName + " was not found"
		}
		if pvc.VolumeName == "" {
			return "persistent volume claim " + vol.ClaimName + " is not bound"
		}
		pv, ok := findPV(snap.PVs, pvc.VolumeName)
		if !ok || len(pv.NodeAffinity) == 0 {
			continue
		}
		match, err := nodeAffinityMatches(pv.NodeAffinity, node)
		if err != nil {
			return "volume " + pv.Name + " node affinity is invalid: " + err.Error()
		}
		if !match {
			return "volume " + pv.Name + " is pinned to another node or zone"
		}
	}
	return ""
}

func antiAffinityReject(pod model.Pod, node model.Node, placed []placedPod, snap model.Snapshot) string {
	for _, term := range pod.AntiAffinity {
		if term.TopologyKey == "" {
			continue
		}
		want, ok := node.Labels[term.TopologyKey]
		if !ok {
			continue
		}
		for _, other := range placed {
			if other.pod.Namespace == pod.Namespace && other.pod.Name == pod.Name {
				continue
			}
			otherNode, found := findNode(snap.Nodes, other.node)
			if !found || otherNode.Labels[term.TopologyKey] != want {
				continue
			}
			if !namespaceAllowed(term, other.pod.Namespace, snap) {
				continue
			}
			match, err := labelsMatch(&model.LabelSelector{MatchLabels: term.MatchLabels, MatchExpressions: term.MatchExpressions}, other.pod.Labels)
			if err != nil {
				return "pod anti-affinity selector is invalid: " + err.Error()
			}
			if match {
				return "required pod anti-affinity conflicts with " + other.pod.Key()
			}
		}
	}
	return ""
}

func affinityReject(pod model.Pod, node model.Node, placed []placedPod, snap model.Snapshot) string {
	for _, term := range pod.PodAffinity {
		if term.TopologyKey == "" {
			continue
		}
		want, ok := node.Labels[term.TopologyKey]
		if !ok {
			return "required pod affinity needs label " + term.TopologyKey
		}
		found := false
		for _, other := range placed {
			if other.pod.Namespace == pod.Namespace && other.pod.Name == pod.Name {
				continue
			}
			otherNode, foundNode := findNode(snap.Nodes, other.node)
			if !foundNode || otherNode.Labels[term.TopologyKey] != want {
				continue
			}
			if !namespaceAllowed(term, other.pod.Namespace, snap) {
				continue
			}
			match, err := labelsMatch(&model.LabelSelector{MatchLabels: term.MatchLabels, MatchExpressions: term.MatchExpressions}, other.pod.Labels)
			if err != nil {
				return "pod affinity selector is invalid: " + err.Error()
			}
			if match {
				found = true
				break
			}
		}
		if !found {
			return "required pod affinity has no matching pod on " + term.TopologyKey + "=" + want
		}
	}
	return ""
}

func namespaceAllowed(term model.AntiAffinityTerm, namespace string, snap model.Snapshot) bool {
	if term.NamespaceSelector == nil && len(term.Namespaces) == 0 {
		return true
	}
	for _, name := range term.Namespaces {
		if name == namespace {
			return true
		}
	}
	if term.NamespaceSelector == nil {
		return false
	}
	// An empty selector matches every namespace. A non-empty selector is
	// treated the same way because namespace labels are not part of the snapshot.
	return true
}

func spreadReject(pod model.Pod, node model.Node, placed []placedPod, snap model.Snapshot) string {
	for _, spread := range pod.TopologySpread {
		if spread.WhenUnsatisfiable != "" && spread.WhenUnsatisfiable != "DoNotSchedule" {
			continue
		}
		if spread.TopologyKey == "" || spread.MaxSkew < 1 {
			continue
		}
		selector := &model.LabelSelector{MatchLabels: spread.MatchLabels, MatchExpressions: spread.MatchExpressions}
		counts := map[string]int{}
		for _, other := range placed {
			if other.pod.Namespace != pod.Namespace {
				continue
			}
			match, err := labelsMatch(selector, other.pod.Labels)
			if err != nil || !match {
				continue
			}
			otherNode, ok := findNode(snap.Nodes, other.node)
			if !ok {
				continue
			}
			counts[otherNode.Labels[spread.TopologyKey]]++
		}
		target := node.Labels[spread.TopologyKey]
		counts[target]++
		minCount, maxCount := counts[target], counts[target]
		for _, n := range snap.Nodes {
			if !n.Ready || n.Unschedulable {
				continue
			}
			value := n.Labels[spread.TopologyKey]
			if counts[value] < minCount {
				minCount = counts[value]
			}
			if counts[value] > maxCount {
				maxCount = counts[value]
			}
		}
		if int32(maxCount-minCount) > spread.MaxSkew {
			return fmt.Sprintf("topology spread on %s would exceed maxSkew %d", spread.TopologyKey, spread.MaxSkew)
		}
	}
	return ""
}

func fits(allocatable, used, request model.Resources) bool {
	return allocatable.MilliCPU-used.MilliCPU >= request.MilliCPU &&
		allocatable.MemoryBytes-used.MemoryBytes >= request.MemoryBytes &&
		allocatable.EphemeralBytes-used.EphemeralBytes >= request.EphemeralBytes
}

func addResources(a, b model.Resources) model.Resources {
	return model.Resources{
		MilliCPU:       a.MilliCPU + b.MilliCPU,
		MemoryBytes:    a.MemoryBytes + b.MemoryBytes,
		EphemeralBytes: a.EphemeralBytes + b.EphemeralBytes,
	}
}

func findPVC(pvcs []model.PVC, namespace, name string) (model.PVC, bool) {
	for _, pvc := range pvcs {
		if pvc.Namespace == namespace && pvc.Name == name {
			return pvc, true
		}
	}
	return model.PVC{}, false
}

func findPV(pvs []model.PV, name string) (model.PV, bool) {
	for _, pv := range pvs {
		if pv.Name == name {
			return pv, true
		}
	}
	return model.PV{}, false
}

func findNode(nodes []model.Node, name string) (model.Node, bool) {
	for _, node := range nodes {
		if node.Name == name {
			return node, true
		}
	}
	return model.Node{}, false
}
