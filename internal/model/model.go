// Package model holds the cluster snapshot Drain Proof analyzes.
// The analyzer never talks to the API server. Loaders fill this snapshot
// from a live cluster or from a JSON fixture.
package model

// Snapshot is a read-only view of the objects that affect a node drain.
type Snapshot struct {
	Nodes       []Node       `json:"nodes"`
	Pods        []Pod        `json:"pods"`
	PDBs        []PDB        `json:"pdbs"`
	PVCs        []PVC        `json:"pvcs"`
	PVs         []PV         `json:"pvs"`
	Controllers []Controller `json:"controllers"`
}

// Node is the scheduling-relevant state of one node.
type Node struct {
	Name          string            `json:"name"`
	Ready         bool              `json:"ready"`
	Unschedulable bool              `json:"unschedulable"`
	Labels        map[string]string `json:"labels,omitempty"`
	Taints        []Taint           `json:"taints,omitempty"`
	Allocatable   Resources         `json:"allocatable"`
}

// Taint is a node taint.
type Taint struct {
	Key    string `json:"key"`
	Value  string `json:"value,omitempty"`
	Effect string `json:"effect"`
}

// Resources are CPU, memory, and ephemeral storage in base units.
// MilliCPU is thousandths of a core. Memory and ephemeral storage are bytes.
type Resources struct {
	MilliCPU       int64 `json:"milliCPU"`
	MemoryBytes    int64 `json:"memoryBytes"`
	EphemeralBytes int64 `json:"ephemeralBytes"`
}

// Pod is one pod and the constraints that decide whether it can move.
type Pod struct {
	Namespace      string             `json:"namespace"`
	Name           string             `json:"name"`
	Node           string             `json:"node,omitempty"`
	Labels         map[string]string  `json:"labels,omitempty"`
	Phase          string             `json:"phase"`
	Ready          bool               `json:"ready"`
	Terminating    bool               `json:"terminating,omitempty"`
	Mirror         bool               `json:"mirror,omitempty"`
	OwnerKind      string             `json:"ownerKind,omitempty"`
	OwnerName      string             `json:"ownerName,omitempty"`
	RestartPolicy  string             `json:"restartPolicy,omitempty"`
	Requests       Resources          `json:"requests"`
	NodeSelector   map[string]string  `json:"nodeSelector,omitempty"`
	NodeAffinity   []NodeSelectorTerm `json:"nodeAffinity,omitempty"`
	Tolerations    []Toleration       `json:"tolerations,omitempty"`
	AntiAffinity   []AntiAffinityTerm `json:"antiAffinity,omitempty"`
	PodAffinity    []AntiAffinityTerm `json:"podAffinity,omitempty"`
	TopologySpread []TopologySpread   `json:"topologySpread,omitempty"`
	Volumes        []Volume           `json:"volumes,omitempty"`
}

// Key returns namespace/name.
func (p Pod) Key() string {
	return p.Namespace + "/" + p.Name
}

// Volume is a pod volume that changes drain or reschedule behavior.
type Volume struct {
	Name      string `json:"name"`
	EmptyDir  bool   `json:"emptyDir,omitempty"`
	HostPath  bool   `json:"hostPath,omitempty"`
	ClaimName string `json:"claimName,omitempty"`
}

// Toleration matches a node taint.
type Toleration struct {
	Key      string `json:"key,omitempty"`
	Operator string `json:"operator,omitempty"`
	Value    string `json:"value,omitempty"`
	Effect   string `json:"effect,omitempty"`
}

// NodeSelectorTerm is one required node-affinity term. Terms are ORed.
type NodeSelectorTerm struct {
	MatchExpressions []NodeSelectorRequirement `json:"matchExpressions,omitempty"`
	MatchFields      []NodeSelectorRequirement `json:"matchFields,omitempty"`
}

// NodeSelectorRequirement is one label or field match.
type NodeSelectorRequirement struct {
	Key      string   `json:"key"`
	Operator string   `json:"operator"`
	Values   []string `json:"values,omitempty"`
}

// AntiAffinityTerm is a required pod anti-affinity rule.
type AntiAffinityTerm struct {
	TopologyKey       string             `json:"topologyKey"`
	MatchLabels       map[string]string  `json:"matchLabels,omitempty"`
	MatchExpressions  []LabelRequirement `json:"matchExpressions,omitempty"`
	NamespaceSelector *LabelSelector     `json:"namespaceSelector,omitempty"`
	Namespaces        []string           `json:"namespaces,omitempty"`
}

// TopologySpread is a DoNotSchedule topology spread constraint.
type TopologySpread struct {
	MaxSkew           int32              `json:"maxSkew"`
	TopologyKey       string             `json:"topologyKey"`
	WhenUnsatisfiable string             `json:"whenUnsatisfiable"`
	MatchLabels       map[string]string  `json:"matchLabels,omitempty"`
	MatchExpressions  []LabelRequirement `json:"matchExpressions,omitempty"`
}

// LabelSelector selects objects by labels.
type LabelSelector struct {
	MatchLabels      map[string]string  `json:"matchLabels,omitempty"`
	MatchExpressions []LabelRequirement `json:"matchExpressions,omitempty"`
}

// LabelRequirement is one set-based label match.
type LabelRequirement struct {
	Key      string   `json:"key"`
	Operator string   `json:"operator"`
	Values   []string `json:"values,omitempty"`
}

// PDB is a PodDisruptionBudget.
type PDB struct {
	Namespace                  string         `json:"namespace"`
	Name                       string         `json:"name"`
	Selector                   *LabelSelector `json:"selector"`
	MinAvailable               string         `json:"minAvailable,omitempty"`
	MaxUnavailable             string         `json:"maxUnavailable,omitempty"`
	UnhealthyPodEvictionPolicy string         `json:"unhealthyPodEvictionPolicy,omitempty"`
	StatusDisruptionsAllowed   *int32         `json:"statusDisruptionsAllowed,omitempty"`
}

// Key returns namespace/name.
func (p PDB) Key() string {
	return p.Namespace + "/" + p.Name
}

// PVC is a persistent volume claim.
type PVC struct {
	Namespace  string `json:"namespace"`
	Name       string `json:"name"`
	VolumeName string `json:"volumeName,omitempty"`
	Phase      string `json:"phase,omitempty"`
}

// PV is a persistent volume and its node affinity, if any.
type PV struct {
	Name         string             `json:"name"`
	NodeAffinity []NodeSelectorTerm `json:"nodeAffinity,omitempty"`
}

// Controller is a workload that recreates pods and may declare quorum.
type Controller struct {
	Kind        string            `json:"kind"`
	Namespace   string            `json:"namespace"`
	Name        string            `json:"name"`
	Replicas    int32             `json:"replicas"`
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
	OwnerKind   string            `json:"ownerKind,omitempty"`
	OwnerName   string            `json:"ownerName,omitempty"`
}

// Key returns kind/namespace/name.
func (c Controller) Key() string {
	return c.Kind + "/" + c.Namespace + "/" + c.Name
}
