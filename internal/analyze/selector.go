package analyze

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/amirhnahmadabadi/drain-proof/internal/model"
)

func labelsMatch(selector *model.LabelSelector, labels map[string]string) (bool, error) {
	if selector == nil {
		// A nil PDB selector matches no pods. An empty selector matches all pods.
		return false, nil
	}
	for key, want := range selector.MatchLabels {
		if labels[key] != want {
			return false, nil
		}
	}
	for _, req := range selector.MatchExpressions {
		ok, err := matchExpression(req, labels)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func matchExpression(req model.LabelRequirement, labels map[string]string) (bool, error) {
	value, present := labels[req.Key]
	switch req.Operator {
	case "In":
		if !present {
			return false, nil
		}
		return contains(req.Values, value), nil
	case "NotIn":
		if !present {
			return true, nil
		}
		return !contains(req.Values, value), nil
	case "Exists":
		return present, nil
	case "DoesNotExist":
		return !present, nil
	default:
		return false, fmt.Errorf("unsupported label operator %q", req.Operator)
	}
}

func nodeSelectorMatches(selector map[string]string, labels map[string]string) bool {
	for key, want := range selector {
		if labels[key] != want {
			return false
		}
	}
	return true
}

func nodeAffinityMatches(terms []model.NodeSelectorTerm, node model.Node) (bool, error) {
	if len(terms) == 0 {
		return true, nil
	}
	for _, term := range terms {
		ok, err := nodeTermMatches(term, node)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func nodeTermMatches(term model.NodeSelectorTerm, node model.Node) (bool, error) {
	for _, req := range term.MatchExpressions {
		ok, err := nodeRequirementMatches(req, node.Labels, true)
		if err != nil || !ok {
			return ok, err
		}
	}
	fields := map[string]string{"metadata.name": node.Name}
	for _, req := range term.MatchFields {
		ok, err := nodeRequirementMatches(req, fields, false)
		if err != nil || !ok {
			return ok, err
		}
	}
	return true, nil
}

func nodeRequirementMatches(req model.NodeSelectorRequirement, values map[string]string, labels bool) (bool, error) {
	value, present := values[req.Key]
	switch req.Operator {
	case "In":
		return present && contains(req.Values, value), nil
	case "NotIn":
		return !present || !contains(req.Values, value), nil
	case "Exists":
		return present, nil
	case "DoesNotExist":
		return !present, nil
	case "Gt", "Lt":
		if !labels {
			return false, fmt.Errorf("operator %s is valid only for labels", req.Operator)
		}
		if !present || len(req.Values) != 1 {
			return false, nil
		}
		left, err1 := strconv.ParseInt(value, 10, 64)
		right, err2 := strconv.ParseInt(req.Values[0], 10, 64)
		if err1 != nil || err2 != nil {
			return false, nil
		}
		if req.Operator == "Gt" {
			return left > right, nil
		}
		return left < right, nil
	default:
		return false, fmt.Errorf("unsupported node selector operator %q", req.Operator)
	}
}

func tolerates(taint model.Taint, tolerations []model.Toleration) bool {
	if taint.Effect != "NoSchedule" && taint.Effect != "NoExecute" {
		return true
	}
	for _, tol := range tolerations {
		if tol.Effect != "" && tol.Effect != taint.Effect {
			continue
		}
		operator := tol.Operator
		if operator == "" {
			operator = "Equal"
		}
		switch operator {
		case "Exists":
			if tol.Key == "" || tol.Key == taint.Key {
				return true
			}
		case "Equal":
			if tol.Key == taint.Key && tol.Value == taint.Value {
				return true
			}
		}
	}
	return false
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func parseIntOrPercent(raw string) (value int, percent bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false, fmt.Errorf("empty disruption value")
	}
	if strings.HasSuffix(raw, "%") {
		n, err := strconv.Atoi(strings.TrimSuffix(raw, "%"))
		if err != nil || n < 0 {
			return 0, false, fmt.Errorf("invalid percentage %q", raw)
		}
		return n, true, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, false, fmt.Errorf("invalid integer %q", raw)
	}
	return n, false, nil
}

func scaledValue(raw string, total int, roundUp bool) (int, error) {
	n, percent, err := parseIntOrPercent(raw)
	if err != nil {
		return 0, err
	}
	if !percent {
		return n, nil
	}
	if total == 0 {
		return 0, nil
	}
	product := n * total
	if roundUp {
		return (product + 99) / 100, nil
	}
	return product / 100, nil
}
