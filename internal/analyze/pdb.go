package analyze

import (
	"fmt"

	"github.com/amirhnahmadabadi/drain-proof/internal/model"
)

type pdbBudget struct {
	pdb             model.PDB
	disruptionsLeft int
	desiredHealthy  int
	healthy         int
	expected        int
	invalid         string
}

func buildBudgets(snap model.Snapshot) ([]pdbBudget, []Finding) {
	var findings []Finding
	budgets := make([]pdbBudget, 0, len(snap.PDBs))
	for _, pdb := range snap.PDBs {
		budget, finding := computeBudget(pdb, snap.Pods)
		if finding != nil {
			findings = append(findings, *finding)
		}
		budgets = append(budgets, budget)
	}
	return budgets, findings
}

func computeBudget(pdb model.PDB, pods []model.Pod) (pdbBudget, *Finding) {
	budget := pdbBudget{pdb: pdb}
	if pdb.Selector == nil {
		budget.invalid = "selector is missing, so the budget matches no pods"
		return budget, &Finding{
			Severity: SeverityReview,
			Code:     "PDB_SELECTOR_MISSING",
			Object:   "PodDisruptionBudget/" + pdb.Key(),
			Message:  "PodDisruptionBudget " + pdb.Key() + " has no selector and matches no pods.",
		}
	}
	if (pdb.MinAvailable == "") == (pdb.MaxUnavailable == "") {
		budget.invalid = "exactly one of minAvailable or maxUnavailable must be set"
		return budget, &Finding{
			Severity: SeverityBlock,
			Code:     "PDB_INVALID",
			Object:   "PodDisruptionBudget/" + pdb.Key(),
			Message:  "PodDisruptionBudget " + pdb.Key() + " must set exactly one of minAvailable or maxUnavailable.",
		}
	}

	expected, healthy := 0, 0
	for _, pod := range pods {
		if pod.Namespace != pdb.Namespace || pod.Terminating || terminal(pod) {
			continue
		}
		ok, err := labelsMatch(pdb.Selector, pod.Labels)
		if err != nil {
			budget.invalid = err.Error()
			return budget, &Finding{
				Severity: SeverityBlock,
				Code:     "PDB_SELECTOR_INVALID",
				Object:   "PodDisruptionBudget/" + pdb.Key(),
				Message:  "PodDisruptionBudget " + pdb.Key() + " selector is invalid: " + err.Error(),
			}
		}
		if !ok {
			continue
		}
		expected++
		if pod.Ready {
			healthy++
		}
	}

	var desired int
	var err error
	if pdb.MinAvailable != "" {
		desired, err = scaledValue(pdb.MinAvailable, expected, true)
	} else {
		var unavailable int
		unavailable, err = scaledValue(pdb.MaxUnavailable, expected, false)
		desired = expected - unavailable
	}
	if err != nil {
		budget.invalid = err.Error()
		return budget, &Finding{
			Severity: SeverityBlock,
			Code:     "PDB_INVALID",
			Object:   "PodDisruptionBudget/" + pdb.Key(),
			Message:  "PodDisruptionBudget " + pdb.Key() + " has an invalid disruption value: " + err.Error(),
		}
	}
	if desired < 0 {
		desired = 0
	}
	left := healthy - desired
	if left < 0 {
		left = 0
	}
	budget.disruptionsLeft = left
	budget.desiredHealthy = desired
	budget.healthy = healthy
	budget.expected = expected
	if pdb.StatusDisruptionsAllowed != nil && int(*pdb.StatusDisruptionsAllowed) != left {
		return budget, &Finding{
			Severity: SeverityReview,
			Code:     "PDB_STATUS_STALE",
			Object:   "PodDisruptionBudget/" + pdb.Key(),
			Message: fmt.Sprintf(
				"PodDisruptionBudget %s status.disruptionsAllowed is %d, but the current pods allow %d. The plan uses the pod count.",
				pdb.Key(), *pdb.StatusDisruptionsAllowed, left,
			),
		}
	}
	return budget, nil
}

func matchingBudgets(budgets []pdbBudget, pod model.Pod) ([]int, error) {
	var indexes []int
	for i, budget := range budgets {
		if budget.pdb.Namespace != pod.Namespace || budget.invalid != "" {
			continue
		}
		ok, err := labelsMatch(budget.pdb.Selector, pod.Labels)
		if err != nil {
			return nil, err
		}
		if ok {
			indexes = append(indexes, i)
		}
	}
	return indexes, nil
}

func terminal(pod model.Pod) bool {
	return pod.Phase == "Succeeded" || pod.Phase == "Failed"
}

func unhealthyPolicy(pdb model.PDB) string {
	if pdb.UnhealthyPodEvictionPolicy == "AlwaysAllow" {
		return "AlwaysAllow"
	}
	return "IfHealthyBudget"
}
