// Package analyze simulates a node drain and returns a verdict.
// It never cordons, evicts, or writes to the cluster.
package analyze

import (
	"fmt"
	"sort"
	"strings"

	"github.com/amirhnahmadabadi/drain-proof/internal/model"
)

const (
	VerdictBlock   = "BLOCK"
	VerdictReview  = "REVIEW"
	VerdictProceed = "PROCEED"

	SeverityBlock  = "block"
	SeverityReview = "review"
	SeverityInfo   = "info"
)

// Finding is one reason behind the verdict.
type Finding struct {
	Severity string   `json:"severity"`
	Code     string   `json:"code"`
	Object   string   `json:"object,omitempty"`
	Message  string   `json:"message"`
	Evidence []string `json:"evidence,omitempty"`
}

// PodAction is what the simulated drain would do with one pod.
type PodAction struct {
	Pod    string `json:"pod"`
	Action string `json:"action"`
	Reason string `json:"reason"`
}

// Report is the drain plan.
type Report struct {
	Verdict     string      `json:"verdict"`
	Nodes       []string    `json:"nodes"`
	Summary     string      `json:"summary"`
	Findings    []Finding   `json:"findings"`
	Pods        []PodAction `json:"pods"`
	Placements  []Placement `json:"placements,omitempty"`
	Reproducers []string    `json:"reproducers"`
	NotModeled  []string    `json:"notModeled"`
	Options     OptionsView `json:"options"`
}

// Placement is the node chosen for one replacement pod.
type Placement struct {
	Pod  string `json:"pod"`
	Node string `json:"node"`
}

// OptionsView echoes the options used for the plan.
type OptionsView struct {
	IgnoreDaemonSets   bool `json:"ignoreDaemonSets"`
	DeleteEmptyDirData bool `json:"deleteEmptyDirData"`
	Force              bool `json:"force"`
}

// NotModeled lists scheduler behavior the plan does not execute.
var NotModeled = []string{
	"scheduler plugins, extenders, and preemption",
	"device plugins and dynamic resource allocation",
	"preferred affinity and ScheduleAnyway topology spread",
	"admission webhooks and custom controllers",
	"pod startup time after the replacement is created",
	"namespace labels used by pod affinity and anti-affinity namespace selectors",
}

// Plan simulates draining the requested nodes.
func Plan(snap model.Snapshot, opts Options) (Report, error) {
	if len(opts.Nodes) == 0 {
		return Report{}, fmt.Errorf("at least one node is required")
	}
	draining := map[string]struct{}{}
	for _, name := range opts.Nodes {
		name = strings.TrimSpace(name)
		if name == "" {
			return Report{}, fmt.Errorf("node name is empty")
		}
		if _, ok := findNode(snap.Nodes, name); !ok {
			return Report{}, fmt.Errorf("node %q was not found", name)
		}
		draining[name] = struct{}{}
	}

	nodes := append([]string(nil), opts.Nodes...)
	sort.Strings(nodes)

	report := Report{
		Nodes: nodes,
		Options: OptionsView{
			IgnoreDaemonSets:   opts.IgnoreDaemonSets,
			DeleteEmptyDirData: opts.DeleteEmptyDirData,
			Force:              opts.Force,
		},
		NotModeled: append([]string(nil), NotModeled...),
	}

	budgets, pdbFindings := buildBudgets(snap)
	report.Findings = append(report.Findings, pdbFindings...)

	var moving []model.Pod
	pods := append([]model.Pod(nil), snap.Pods...)
	sort.Slice(pods, func(i, j int) bool { return pods[i].Key() < pods[j].Key() })

	for _, pod := range pods {
		if _, hit := draining[pod.Node]; !hit {
			continue
		}
		action, move, findings := classifyPod(pod, opts, budgets, snap)
		report.Pods = append(report.Pods, action)
		report.Findings = append(report.Findings, findings...)
		if move {
			moving = append(moving, pod)
			consumeBudget(budgets, pod)
		}
	}

	report.Findings = append(report.Findings, checkQuorum(snap, draining)...)

	placeFindings, placements := checkPlacement(snap, append([]model.Pod(nil), moving...), draining)
	report.Findings = append(report.Findings, placeFindings...)
	for _, item := range placements {
		report.Placements = append(report.Placements, Placement{Pod: item.pod.Key(), Node: item.node})
	}

	for _, nodeName := range nodes {
		node, _ := findNode(snap.Nodes, nodeName)
		if !node.Ready {
			report.Findings = append(report.Findings, Finding{
				Severity: SeverityReview,
				Code:     "NODE_NOT_READY",
				Object:   "Node/" + nodeName,
				Message:  "Node " + nodeName + " is not Ready. A drain can still be requested, and the node cannot receive replacement pods.",
			})
		}
	}

	report.Verdict = verdictOf(report.Findings)
	report.Summary = summaryOf(report)
	report.Reproducers = reproducers(nodes, opts)
	sortFindings(report.Findings)
	return report, nil
}

func classifyPod(pod model.Pod, opts Options, budgets []pdbBudget, snap model.Snapshot) (PodAction, bool, []Finding) {
	action := PodAction{Pod: pod.Key()}
	switch {
	case pod.Mirror:
		action.Action = "skip"
		action.Reason = "mirror pod created by the kubelet"
		return action, false, nil
	case terminal(pod):
		action.Action = "delete"
		action.Reason = "pod already finished"
		return action, false, nil
	case pod.OwnerKind == "DaemonSet":
		if opts.IgnoreDaemonSets {
			action.Action = "skip"
			action.Reason = "DaemonSet pod stays on the node"
			return action, false, nil
		}
		action.Action = "block"
		action.Reason = "DaemonSet pod requires ignoreDaemonSets"
		return action, false, []Finding{{
			Severity: SeverityBlock,
			Code:     "DAEMONSET_POD",
			Object:   "Pod/" + pod.Key(),
			Message:  "Pod " + pod.Key() + " is managed by a DaemonSet. kubectl drain stops unless DaemonSet pods are ignored.",
		}}
	case pod.OwnerKind == "":
		if !opts.Force {
			action.Action = "block"
			action.Reason = "bare pod is not recreated by a controller"
			return action, false, []Finding{{
				Severity: SeverityBlock,
				Code:     "BARE_POD",
				Object:   "Pod/" + pod.Key(),
				Message:  "Pod " + pod.Key() + " has no controller. kubectl drain stops unless force is set, and the pod is not recreated.",
			}}
		}
		action.Action = "delete"
		action.Reason = "bare pod would be deleted and not recreated"
		return action, false, []Finding{{
			Severity: SeverityReview,
			Code:     "BARE_POD_FORCE",
			Object:   "Pod/" + pod.Key(),
			Message:  "Pod " + pod.Key() + " has no controller. Force deletes it and nothing recreates it.",
		}}
	}

	var findings []Finding
	if hasEmptyDir(pod) && !opts.DeleteEmptyDirData {
		action.Action = "block"
		action.Reason = "emptyDir data would be deleted"
		return action, false, []Finding{{
			Severity: SeverityBlock,
			Code:     "EMPTYDIR",
			Object:   "Pod/" + pod.Key(),
			Message:  "Pod " + pod.Key() + " uses emptyDir. kubectl drain stops unless local data deletion is allowed.",
		}}
	}
	if hasEmptyDir(pod) && opts.DeleteEmptyDirData {
		findings = append(findings, Finding{
			Severity: SeverityReview,
			Code:     "EMPTYDIR_DELETE",
			Object:   "Pod/" + pod.Key(),
			Message:  "Pod " + pod.Key() + " uses emptyDir. Allowing the drain deletes that local data.",
		})
	}
	if hasHostPath(pod) {
		findings = append(findings, Finding{
			Severity: SeverityReview,
			Code:     "HOSTPATH",
			Object:   "Pod/" + pod.Key(),
			Message:  "Pod " + pod.Key() + " uses hostPath. Data on this node does not move with the replacement pod.",
		})
	}
	if pod.OwnerKind == "Job" && pod.RestartPolicy == "Never" {
		findings = append(findings, Finding{
			Severity: SeverityReview,
			Code:     "JOB_NO_RESTART",
			Object:   "Pod/" + pod.Key(),
			Message:  "Pod " + pod.Key() + " belongs to a Job with restartPolicy Never. Eviction fails the pod instead of recreating it.",
		})
	}
	if replicas, ok := controllerReplicas(pod, snap.Controllers); ok && replicas == 1 {
		findings = append(findings, Finding{
			Severity: SeverityReview,
			Code:     "SINGLE_REPLICA",
			Object:   "Pod/" + pod.Key(),
			Message:  "Pod " + pod.Key() + " is the only replica of its controller. The drain causes downtime until the replacement is ready.",
		})
	}
	if podUsesNamespaceSelector(pod) {
		findings = append(findings, Finding{
			Severity: SeverityReview,
			Code:     "NAMESPACE_SELECTOR_UNMODELED",
			Object:   "Pod/" + pod.Key(),
			Message:  "Pod " + pod.Key() + " uses a pod affinity or anti-affinity namespace selector. Namespace labels are not loaded, so that selector is treated as matching every namespace.",
		})
	}

	pdbFindings, blocked := pdbBlocks(pod, budgets)
	findings = append(findings, pdbFindings...)
	if blocked {
		action.Action = "block"
		action.Reason = "PodDisruptionBudget allows no further disruption"
		return action, false, findings
	}

	action.Action = "evict"
	action.Reason = "controller should recreate the pod"
	return action, true, findings
}

func pdbBlocks(pod model.Pod, budgets []pdbBudget) ([]Finding, bool) {
	indexes, err := matchingBudgets(budgets, pod)
	if err != nil {
		return []Finding{{
			Severity: SeverityBlock,
			Code:     "PDB_SELECTOR_INVALID",
			Object:   "Pod/" + pod.Key(),
			Message:  "A PodDisruptionBudget selector could not be evaluated for pod " + pod.Key() + ": " + err.Error(),
		}}, true
	}
	healthy := pod.Ready && !pod.Terminating
	var findings []Finding
	blocked := false
	for _, index := range indexes {
		budget := budgets[index]
		if budget.invalid != "" {
			continue
		}
		if !healthy && unhealthyPolicy(budget.pdb) == "AlwaysAllow" {
			continue
		}
		if budget.disruptionsLeft <= 0 {
			blocked = true
			findings = append(findings, Finding{
				Severity: SeverityBlock,
				Code:     "PDB_BLOCKS",
				Object:   "PodDisruptionBudget/" + budget.pdb.Key(),
				Message: fmt.Sprintf(
					"PodDisruptionBudget %s blocks eviction of %s. Healthy pods: %d. Desired healthy: %d. Disruptions left in this plan: %d.",
					budget.pdb.Key(), pod.Key(), budget.healthy, budget.desiredHealthy, budget.disruptionsLeft,
				),
			})
		}
	}
	return findings, blocked
}

func consumeBudget(budgets []pdbBudget, pod model.Pod) {
	if !pod.Ready || pod.Terminating {
		return
	}
	indexes, err := matchingBudgets(budgets, pod)
	if err != nil {
		return
	}
	for _, index := range indexes {
		if budgets[index].disruptionsLeft > 0 {
			budgets[index].disruptionsLeft--
			budgets[index].healthy--
		}
	}
}

func hasEmptyDir(pod model.Pod) bool {
	for _, vol := range pod.Volumes {
		if vol.EmptyDir {
			return true
		}
	}
	return false
}

func hasHostPath(pod model.Pod) bool {
	for _, vol := range pod.Volumes {
		if vol.HostPath {
			return true
		}
	}
	return false
}

func controllerReplicas(pod model.Pod, controllers []model.Controller) (int32, bool) {
	for _, ctrl := range controllers {
		if ctrl.Namespace != pod.Namespace {
			continue
		}
		if pod.OwnerKind == ctrl.Kind && pod.OwnerName == ctrl.Name {
			return ctrl.Replicas, true
		}
		if pod.OwnerKind == "ReplicaSet" && ctrl.Kind == "ReplicaSet" && ctrl.Name == pod.OwnerName {
			for _, parent := range controllers {
				if parent.Kind == ctrl.OwnerKind && parent.Namespace == ctrl.Namespace && parent.Name == ctrl.OwnerName {
					return parent.Replicas, true
				}
			}
			return ctrl.Replicas, true
		}
	}
	return 0, false
}

func podUsesNamespaceSelector(pod model.Pod) bool {
	terms := append([]model.AntiAffinityTerm(nil), pod.AntiAffinity...)
	terms = append(terms, pod.PodAffinity...)
	for _, term := range terms {
		if term.NamespaceSelector != nil && (len(term.NamespaceSelector.MatchLabels) > 0 || len(term.NamespaceSelector.MatchExpressions) > 0) {
			return true
		}
	}
	return false
}

func verdictOf(findings []Finding) string {
	review := false
	for _, finding := range findings {
		if finding.Severity == SeverityBlock {
			return VerdictBlock
		}
		if finding.Severity == SeverityReview {
			review = true
		}
	}
	if review {
		return VerdictReview
	}
	return VerdictProceed
}

func summaryOf(report Report) string {
	blocks, reviews := 0, 0
	for _, finding := range report.Findings {
		switch finding.Severity {
		case SeverityBlock:
			blocks++
		case SeverityReview:
			reviews++
		}
	}
	switch report.Verdict {
	case VerdictBlock:
		return fmt.Sprintf("Drain of %s is blocked by %d finding(s).", strings.Join(report.Nodes, ", "), blocks)
	case VerdictReview:
		return fmt.Sprintf("Drain of %s can be attempted, with %d item(s) to review.", strings.Join(report.Nodes, ", "), reviews)
	default:
		return fmt.Sprintf("Drain of %s has no modeled blocker. Replacement pods have a candidate node.", strings.Join(report.Nodes, ", "))
	}
}

func reproducers(nodes []string, opts Options) []string {
	var out []string
	for _, node := range nodes {
		cmd := "kubectl drain " + node + " --dry-run=server"
		if opts.IgnoreDaemonSets {
			cmd += " --ignore-daemonsets"
		}
		if opts.DeleteEmptyDirData {
			cmd += " --delete-emptydir-data"
		}
		if opts.Force {
			cmd += " --force"
		}
		out = append(out, cmd)
		out = append(out, "kubectl get pdb -A")
		out = append(out, "kubectl get pods -A --field-selector spec.nodeName="+node)
	}
	return out
}

func sortFindings(findings []Finding) {
	rank := map[string]int{SeverityBlock: 0, SeverityReview: 1, SeverityInfo: 2}
	sort.SliceStable(findings, func(i, j int) bool {
		if rank[findings[i].Severity] != rank[findings[j].Severity] {
			return rank[findings[i].Severity] < rank[findings[j].Severity]
		}
		if findings[i].Code != findings[j].Code {
			return findings[i].Code < findings[j].Code
		}
		return findings[i].Object < findings[j].Object
	})
}
