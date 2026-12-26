package analyze

import (
	"strings"
	"testing"

	"github.com/amirhnahmadabadi/drain-proof/internal/model"
)

func TestPDBBlocksWhenMinAvailableEqualsReplicas(t *testing.T) {
	snap := twoNodeCluster()
	snap.Pods = []model.Pod{
		readyPod("shop", "api-0", "worker-a", "api", "ReplicaSet", "api-rs"),
		readyPod("shop", "api-1", "worker-b", "api", "ReplicaSet", "api-rs"),
	}
	snap.Controllers = []model.Controller{
		{Kind: "ReplicaSet", Namespace: "shop", Name: "api-rs", Replicas: 2, OwnerKind: "Deployment", OwnerName: "api"},
		{Kind: "Deployment", Namespace: "shop", Name: "api", Replicas: 2},
	}
	snap.PDBs = []model.PDB{{
		Namespace:    "shop",
		Name:         "api",
		Selector:     &model.LabelSelector{MatchLabels: map[string]string{"app": "api"}},
		MinAvailable: "2",
	}}

	report, err := Plan(snap, DefaultOptions([]string{"worker-a"}))
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != VerdictBlock {
		t.Fatalf("verdict = %s, want BLOCK\n%s", report.Verdict, Text(report))
	}
	if !hasCode(report, "PDB_BLOCKS") {
		t.Fatalf("missing PDB_BLOCKS\n%s", Text(report))
	}
}

func TestHealthyPodCanMove(t *testing.T) {
	snap := twoNodeCluster()
	snap.Pods = []model.Pod{
		readyPod("shop", "web-0", "worker-a", "web", "ReplicaSet", "web-rs"),
		readyPod("shop", "web-1", "worker-b", "web", "ReplicaSet", "web-rs"),
	}
	snap.Controllers = []model.Controller{
		{Kind: "ReplicaSet", Namespace: "shop", Name: "web-rs", Replicas: 2, OwnerKind: "Deployment", OwnerName: "web"},
		{Kind: "Deployment", Namespace: "shop", Name: "web", Replicas: 2},
	}
	snap.PDBs = []model.PDB{{
		Namespace:      "shop",
		Name:           "web",
		Selector:       &model.LabelSelector{MatchLabels: map[string]string{"app": "web"}},
		MaxUnavailable: "1",
	}}

	report, err := Plan(snap, DefaultOptions([]string{"worker-a"}))
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != VerdictProceed {
		t.Fatalf("verdict = %s, want PROCEED\n%s", report.Verdict, Text(report))
	}
	if len(report.Placements) != 1 || report.Placements[0].Node != "worker-b" {
		t.Fatalf("placements = %#v", report.Placements)
	}
}

func TestLocalVolumePinsReplacement(t *testing.T) {
	snap := twoNodeCluster()
	pod := readyPod("data", "db-0", "worker-a", "db", "StatefulSet", "db")
	pod.Volumes = []model.Volume{{Name: "data", ClaimName: "data-db-0"}}
	snap.Pods = []model.Pod{pod}
	snap.Controllers = []model.Controller{{
		Kind: "StatefulSet", Namespace: "data", Name: "db", Replicas: 1,
	}}
	snap.PVCs = []model.PVC{{Namespace: "data", Name: "data-db-0", VolumeName: "pv-db-0", Phase: "Bound"}}
	snap.PVs = []model.PV{{
		Name: "pv-db-0",
		NodeAffinity: []model.NodeSelectorTerm{{
			MatchExpressions: []model.NodeSelectorRequirement{{
				Key: "kubernetes.io/hostname", Operator: "In", Values: []string{"worker-a"},
			}},
		}},
	}}

	report, err := Plan(snap, DefaultOptions([]string{"worker-a"}))
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != VerdictBlock {
		t.Fatalf("verdict = %s, want BLOCK\n%s", report.Verdict, Text(report))
	}
	if !hasCode(report, "NO_SCHEDULE_CANDIDATE") {
		t.Fatalf("missing NO_SCHEDULE_CANDIDATE\n%s", Text(report))
	}
}

func TestQuorumLossBlocksDrain(t *testing.T) {
	snap := model.Snapshot{
		Nodes: []model.Node{
			node("worker-a"), node("worker-b"), node("worker-c"),
		},
		Controllers: []model.Controller{{
			Kind: "StatefulSet", Namespace: "kube-system", Name: "etcd", Replicas: 3,
			Labels: map[string]string{"app": "etcd"},
		}},
		Pods: []model.Pod{
			readyPod("kube-system", "etcd-0", "worker-a", "etcd", "StatefulSet", "etcd"),
			readyPod("kube-system", "etcd-1", "worker-b", "etcd", "StatefulSet", "etcd"),
			readyPod("kube-system", "etcd-2", "worker-c", "etcd", "StatefulSet", "etcd"),
		},
	}

	report, err := Plan(snap, DefaultOptions([]string{"worker-a", "worker-b"}))
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != VerdictBlock || !hasCode(report, "QUORUM_LOST") {
		t.Fatalf("want quorum block\n%s", Text(report))
	}
}

func TestWaveConsumesSharedPDB(t *testing.T) {
	snap := twoNodeCluster()
	snap.Nodes = append(snap.Nodes, node("worker-c"))
	snap.Pods = []model.Pod{
		readyPod("shop", "api-0", "worker-a", "api", "ReplicaSet", "api-rs"),
		readyPod("shop", "api-1", "worker-b", "api", "ReplicaSet", "api-rs"),
		readyPod("shop", "api-2", "worker-c", "api", "ReplicaSet", "api-rs"),
	}
	snap.Controllers = []model.Controller{
		{Kind: "ReplicaSet", Namespace: "shop", Name: "api-rs", Replicas: 3, OwnerKind: "Deployment", OwnerName: "api"},
		{Kind: "Deployment", Namespace: "shop", Name: "api", Replicas: 3},
	}
	snap.PDBs = []model.PDB{{
		Namespace:      "shop",
		Name:           "api",
		Selector:       &model.LabelSelector{MatchLabels: map[string]string{"app": "api"}},
		MaxUnavailable: "1",
	}}

	report, err := Plan(snap, DefaultOptions([]string{"worker-a", "worker-b"}))
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != VerdictBlock || !hasCode(report, "PDB_BLOCKS") {
		t.Fatalf("wave should exhaust maxUnavailable=1\n%s", Text(report))
	}
}

func TestEmptyDirBlocksUnlessAllowed(t *testing.T) {
	snap := twoNodeCluster()
	pod := readyPod("shop", "cache-0", "worker-a", "cache", "ReplicaSet", "cache-rs")
	pod.Volumes = []model.Volume{{Name: "scratch", EmptyDir: true}}
	snap.Pods = []model.Pod{pod}
	snap.Controllers = []model.Controller{
		{Kind: "ReplicaSet", Namespace: "shop", Name: "cache-rs", Replicas: 2, OwnerKind: "Deployment", OwnerName: "cache"},
		{Kind: "Deployment", Namespace: "shop", Name: "cache", Replicas: 2},
	}

	blocked, err := Plan(snap, DefaultOptions([]string{"worker-a"}))
	if err != nil {
		t.Fatal(err)
	}
	if blocked.Verdict != VerdictBlock || !hasCode(blocked, "EMPTYDIR") {
		t.Fatalf("emptyDir should block\n%s", Text(blocked))
	}

	opts := DefaultOptions([]string{"worker-a"})
	opts.DeleteEmptyDirData = true
	reviewed, err := Plan(snap, opts)
	if err != nil {
		t.Fatal(err)
	}
	if reviewed.Verdict != VerdictReview || !hasCode(reviewed, "EMPTYDIR_DELETE") {
		t.Fatalf("allowed emptyDir should be REVIEW\n%s", Text(reviewed))
	}
}

func TestDaemonSetPodIsSkipped(t *testing.T) {
	snap := twoNodeCluster()
	snap.Pods = []model.Pod{
		readyPod("kube-system", "proxy-a", "worker-a", "kube-proxy", "DaemonSet", "kube-proxy"),
	}
	report, err := Plan(snap, DefaultOptions([]string{"worker-a"}))
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != VerdictProceed {
		t.Fatalf("verdict = %s, want PROCEED\n%s", report.Verdict, Text(report))
	}
	if len(report.Pods) != 1 || report.Pods[0].Action != "skip" {
		t.Fatalf("pods = %#v", report.Pods)
	}
}

func TestUntoleratedTaintBlocksReplacement(t *testing.T) {
	snap := twoNodeCluster()
	snap.Nodes[1].Taints = []model.Taint{{Key: "dedicated", Value: "batch", Effect: "NoSchedule"}}
	snap.Pods = []model.Pod{
		readyPod("shop", "web-0", "worker-a", "web", "ReplicaSet", "web-rs"),
	}
	snap.Controllers = []model.Controller{
		{Kind: "ReplicaSet", Namespace: "shop", Name: "web-rs", Replicas: 2, OwnerKind: "Deployment", OwnerName: "web"},
		{Kind: "Deployment", Namespace: "shop", Name: "web", Replicas: 2},
	}
	report, err := Plan(snap, DefaultOptions([]string{"worker-a"}))
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != VerdictBlock || !hasCode(report, "NO_SCHEDULE_CANDIDATE") {
		t.Fatalf("taint should block replacement\n%s", Text(report))
	}
}

func TestRequiredPodAffinityBlocksReplacement(t *testing.T) {
	snap := twoNodeCluster()
	web := readyPod("shop", "web-0", "worker-a", "web", "ReplicaSet", "web-rs")
	web.PodAffinity = []model.AntiAffinityTerm{{
		TopologyKey: "kubernetes.io/hostname",
		MatchLabels: map[string]string{"app": "cache"},
	}}
	cache := readyPod("shop", "cache-0", "worker-a", "cache", "ReplicaSet", "cache-rs")
	cache.NodeSelector = map[string]string{"kubernetes.io/hostname": "worker-a"}
	snap.Pods = []model.Pod{web, cache}
	snap.Controllers = []model.Controller{
		{Kind: "ReplicaSet", Namespace: "shop", Name: "web-rs", Replicas: 1, OwnerKind: "Deployment", OwnerName: "web"},
		{Kind: "Deployment", Namespace: "shop", Name: "web", Replicas: 1},
		{Kind: "ReplicaSet", Namespace: "shop", Name: "cache-rs", Replicas: 1, OwnerKind: "Deployment", OwnerName: "cache"},
		{Kind: "Deployment", Namespace: "shop", Name: "cache", Replicas: 1},
	}

	report, err := Plan(snap, DefaultOptions([]string{"worker-a"}))
	if err != nil {
		t.Fatal(err)
	}
	if report.Verdict != VerdictBlock || !hasCode(report, "NO_SCHEDULE_CANDIDATE") {
		t.Fatalf("pod affinity should block replacement\n%s", Text(report))
	}
}

func TestMissingNodeIsAnError(t *testing.T) {
	_, err := Plan(twoNodeCluster(), DefaultOptions([]string{"missing"}))
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("err = %v", err)
	}
}

func twoNodeCluster() model.Snapshot {
	return model.Snapshot{Nodes: []model.Node{node("worker-a"), node("worker-b")}}
}

func node(name string) model.Node {
	return model.Node{
		Name:  name,
		Ready: true,
		Labels: map[string]string{
			"kubernetes.io/hostname": name,
		},
		Allocatable: model.Resources{MilliCPU: 4000, MemoryBytes: 8 << 30, EphemeralBytes: 20 << 30},
	}
}

func readyPod(ns, name, nodeName, app, ownerKind, ownerName string) model.Pod {
	return model.Pod{
		Namespace: ns,
		Name:      name,
		Node:      nodeName,
		Labels:    map[string]string{"app": app},
		Phase:     "Running",
		Ready:     true,
		OwnerKind: ownerKind,
		OwnerName: ownerName,
		Requests:  model.Resources{MilliCPU: 100, MemoryBytes: 128 << 20},
	}
}

func hasCode(report Report, code string) bool {
	for _, finding := range report.Findings {
		if finding.Code == code {
			return true
		}
	}
	return false
}
