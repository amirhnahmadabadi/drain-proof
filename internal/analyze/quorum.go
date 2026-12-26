package analyze

import (
	"fmt"
	"strings"

	"github.com/amirhnahmadabadi/drain-proof/internal/model"
)

const quorumAnnotation = "drain-proof.dev/quorum"

var quorumNames = map[string]struct{}{
	"etcd":        {},
	"zookeeper":   {},
	"kafka":       {},
	"consul":      {},
	"nats":        {},
	"cockroach":   {},
	"cockroachdb": {},
	"tikv":        {},
	"mongodb":     {},
}

func checkQuorum(snap model.Snapshot, draining map[string]struct{}) []Finding {
	var findings []Finding
	for _, ctrl := range snap.Controllers {
		if ctrl.Kind != "StatefulSet" && ctrl.Kind != "Deployment" {
			continue
		}
		required, reason, ok := quorumRequired(ctrl)
		if !ok {
			continue
		}
		ready := 0
		onDrain := 0
		for _, pod := range snap.Pods {
			if !ownedBy(pod, ctrl, snap.Controllers) {
				continue
			}
			if _, hit := draining[pod.Node]; hit {
				onDrain++
			}
			if pod.Ready && !pod.Terminating && !terminal(pod) {
				if _, hit := draining[pod.Node]; !hit {
					ready++
				}
			}
		}
		if onDrain == 0 {
			continue
		}
		if ready < required {
			findings = append(findings, Finding{
				Severity: SeverityBlock,
				Code:     "QUORUM_LOST",
				Object:   ctrl.Kind + "/" + ctrl.Namespace + "/" + ctrl.Name,
				Message: fmt.Sprintf(
					"%s %s/%s needs %d ready members for quorum (%s). After this drain, %d ready members remain outside the drained nodes.",
					ctrl.Kind, ctrl.Namespace, ctrl.Name, required, reason, ready,
				),
			})
		}
	}
	return findings
}

func quorumRequired(ctrl model.Controller) (int, string, bool) {
	if raw, ok := ctrl.Annotations[quorumAnnotation]; ok {
		raw = strings.TrimSpace(strings.ToLower(raw))
		if raw == "majority" {
			return majority(int(ctrl.Replicas)), "annotation drain-proof.dev/quorum=majority", true
		}
		n, percent, err := parseIntOrPercent(raw)
		if err == nil && !percent && n > 0 {
			return n, "annotation drain-proof.dev/quorum=" + raw, true
		}
	}
	if ctrl.Kind != "StatefulSet" || ctrl.Replicas < 3 {
		return 0, "", false
	}
	name := controllerName(ctrl)
	if _, ok := quorumNames[name]; ok {
		return majority(int(ctrl.Replicas)), "known quorum workload " + name, true
	}
	return 0, "", false
}

func controllerName(ctrl model.Controller) string {
	for _, key := range []string{"app.kubernetes.io/name", "app"} {
		if value := strings.ToLower(ctrl.Labels[key]); value != "" {
			return value
		}
	}
	return strings.ToLower(ctrl.Name)
}

func majority(replicas int) int {
	if replicas <= 0 {
		return 1
	}
	return replicas/2 + 1
}

func ownedBy(pod model.Pod, ctrl model.Controller, controllers []model.Controller) bool {
	if pod.Namespace != ctrl.Namespace {
		return false
	}
	if pod.OwnerKind == ctrl.Kind && pod.OwnerName == ctrl.Name {
		return true
	}
	if pod.OwnerKind != "ReplicaSet" {
		return false
	}
	for _, rs := range controllers {
		if rs.Kind == "ReplicaSet" && rs.Namespace == pod.Namespace && rs.Name == pod.OwnerName {
			return rs.OwnerKind == ctrl.Kind && rs.OwnerName == ctrl.Name
		}
	}
	return false
}
