package analyze

import (
	"fmt"
	"sort"

	"github.com/amirhnahmadabadi/drain-proof/internal/model"
)

// PDBExplanation is the live budget for one PodDisruptionBudget.
type PDBExplanation struct {
	Namespace          string   `json:"namespace"`
	Name               string   `json:"name"`
	MinAvailable       string   `json:"minAvailable,omitempty"`
	MaxUnavailable     string   `json:"maxUnavailable,omitempty"`
	ExpectedPods       int      `json:"expectedPods"`
	HealthyPods        int      `json:"healthyPods"`
	DesiredHealthy     int      `json:"desiredHealthy"`
	DisruptionsAllowed int      `json:"disruptionsAllowed"`
	Pods               []string `json:"pods"`
	Note               string   `json:"note,omitempty"`
}

// ExplainPDB computes the current disruption budget from pods.
func ExplainPDB(snap model.Snapshot, namespace, name string) (PDBExplanation, error) {
	for _, pdb := range snap.PDBs {
		if pdb.Namespace != namespace || pdb.Name != name {
			continue
		}
		budget, finding := computeBudget(pdb, snap.Pods)
		out := PDBExplanation{
			Namespace:          pdb.Namespace,
			Name:               pdb.Name,
			MinAvailable:       pdb.MinAvailable,
			MaxUnavailable:     pdb.MaxUnavailable,
			ExpectedPods:       budget.expected,
			HealthyPods:        budget.healthy,
			DesiredHealthy:     budget.desiredHealthy,
			DisruptionsAllowed: budget.disruptionsLeft,
		}
		for _, pod := range snap.Pods {
			if pod.Namespace != pdb.Namespace || pod.Terminating || terminal(pod) {
				continue
			}
			ok, err := labelsMatch(pdb.Selector, pod.Labels)
			if err != nil || !ok {
				continue
			}
			state := "unhealthy"
			if pod.Ready {
				state = "healthy"
			}
			out.Pods = append(out.Pods, pod.Key()+" "+state+" node="+pod.Node)
		}
		sort.Strings(out.Pods)
		if finding != nil {
			out.Note = finding.Message
		}
		if budget.invalid != "" && out.Note == "" {
			out.Note = budget.invalid
		}
		return out, nil
	}
	return PDBExplanation{}, fmt.Errorf("pod disruption budget %s/%s was not found", namespace, name)
}
