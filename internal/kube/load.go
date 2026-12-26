// Package kube loads a read-only snapshot from a Kubernetes cluster.
package kube

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/amirhnahmadabadi/drain-proof/internal/model"
)

// ClientConfig selects the kubeconfig and context.
type ClientConfig struct {
	Kubeconfig string
	Context    string
	Timeout    time.Duration
}

// Load reads the objects required to plan a drain. It only lists resources.
func Load(ctx context.Context, cfg ClientConfig) (model.Snapshot, error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	client, err := newClient(cfg)
	if err != nil {
		return model.Snapshot{}, err
	}

	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return model.Snapshot{}, fmt.Errorf("list nodes: %w", err)
	}
	pods, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return model.Snapshot{}, fmt.Errorf("list pods: %w", err)
	}
	pdbs, err := client.PolicyV1().PodDisruptionBudgets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return model.Snapshot{}, fmt.Errorf("list pod disruption budgets: %w", err)
	}
	pvcs, err := client.CoreV1().PersistentVolumeClaims("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return model.Snapshot{}, fmt.Errorf("list persistent volume claims: %w", err)
	}
	pvs, err := client.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return model.Snapshot{}, fmt.Errorf("list persistent volumes: %w", err)
	}
	deployments, err := client.AppsV1().Deployments("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return model.Snapshot{}, fmt.Errorf("list deployments: %w", err)
	}
	statefulSets, err := client.AppsV1().StatefulSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return model.Snapshot{}, fmt.Errorf("list statefulsets: %w", err)
	}
	replicaSets, err := client.AppsV1().ReplicaSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return model.Snapshot{}, fmt.Errorf("list replicasets: %w", err)
	}
	daemonSets, err := client.AppsV1().DaemonSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return model.Snapshot{}, fmt.Errorf("list daemonsets: %w", err)
	}

	snap := model.Snapshot{}
	for _, node := range nodes.Items {
		snap.Nodes = append(snap.Nodes, convertNode(node))
	}
	for _, pod := range pods.Items {
		snap.Pods = append(snap.Pods, convertPod(pod))
	}
	for _, pdb := range pdbs.Items {
		snap.PDBs = append(snap.PDBs, convertPDB(pdb))
	}
	for _, pvc := range pvcs.Items {
		snap.PVCs = append(snap.PVCs, model.PVC{
			Namespace:  pvc.Namespace,
			Name:       pvc.Name,
			VolumeName: pvc.Spec.VolumeName,
			Phase:      string(pvc.Status.Phase),
		})
	}
	for _, pv := range pvs.Items {
		snap.PVs = append(snap.PVs, convertPV(pv))
	}
	for _, item := range deployments.Items {
		snap.Controllers = append(snap.Controllers, convertDeployment(item))
	}
	for _, item := range statefulSets.Items {
		snap.Controllers = append(snap.Controllers, convertStatefulSet(item))
	}
	for _, item := range replicaSets.Items {
		snap.Controllers = append(snap.Controllers, convertReplicaSet(item))
	}
	for _, item := range daemonSets.Items {
		kind, name := controllerOwner(item.OwnerReferences)
		replicas := int32(0)
		if item.Status.DesiredNumberScheduled > 0 {
			replicas = item.Status.DesiredNumberScheduled
		}
		snap.Controllers = append(snap.Controllers, model.Controller{
			Kind:        "DaemonSet",
			Namespace:   item.Namespace,
			Name:        item.Name,
			Replicas:    replicas,
			Labels:      item.Labels,
			Annotations: item.Annotations,
			OwnerKind:   kind,
			OwnerName:   name,
		})
	}
	return snap, nil
}

func newClient(cfg ClientConfig) (kubernetes.Interface, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if cfg.Kubeconfig != "" {
		rules.ExplicitPath = cfg.Kubeconfig
	}
	overrides := &clientcmd.ConfigOverrides{}
	if cfg.Context != "" {
		overrides.CurrentContext = cfg.Context
	}
	restConfig, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides).ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig: %w", err)
	}
	client, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("create kubernetes client: %w", err)
	}
	return client, nil
}

func convertNode(node corev1.Node) model.Node {
	ready := false
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady && condition.Status == corev1.ConditionTrue {
			ready = true
		}
	}
	out := model.Node{
		Name:          node.Name,
		Ready:         ready,
		Unschedulable: node.Spec.Unschedulable,
		Labels:        node.Labels,
		Allocatable:   resourcesFromList(node.Status.Allocatable),
	}
	for _, taint := range node.Spec.Taints {
		out.Taints = append(out.Taints, model.Taint{
			Key:    taint.Key,
			Value:  taint.Value,
			Effect: string(taint.Effect),
		})
	}
	return out
}

func convertPod(pod corev1.Pod) model.Pod {
	kind, name := controllerOwner(pod.OwnerReferences)
	out := model.Pod{
		Namespace:     pod.Namespace,
		Name:          pod.Name,
		Node:          pod.Spec.NodeName,
		Labels:        pod.Labels,
		Phase:         string(pod.Status.Phase),
		Ready:         podReady(pod),
		Terminating:   pod.DeletionTimestamp != nil,
		Mirror:        pod.Annotations[corev1.MirrorPodAnnotationKey] != "",
		OwnerKind:     kind,
		OwnerName:     name,
		RestartPolicy: string(pod.Spec.RestartPolicy),
		Requests:      podRequests(pod),
		NodeSelector:  pod.Spec.NodeSelector,
	}
	for _, tol := range pod.Spec.Tolerations {
		out.Tolerations = append(out.Tolerations, model.Toleration{
			Key:      tol.Key,
			Operator: string(tol.Operator),
			Value:    tol.Value,
			Effect:   string(tol.Effect),
		})
	}
	if pod.Spec.Affinity != nil {
		if pod.Spec.Affinity.NodeAffinity != nil && pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution != nil {
			for _, term := range pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms {
				out.NodeAffinity = append(out.NodeAffinity, convertNodeTerm(term))
			}
		}
		if pod.Spec.Affinity.PodAntiAffinity != nil {
			for _, term := range pod.Spec.Affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution {
				out.AntiAffinity = append(out.AntiAffinity, convertAntiAffinity(term))
			}
		}
		if pod.Spec.Affinity.PodAffinity != nil {
			for _, term := range pod.Spec.Affinity.PodAffinity.RequiredDuringSchedulingIgnoredDuringExecution {
				out.PodAffinity = append(out.PodAffinity, convertAntiAffinity(term))
			}
		}
	}
	for _, spread := range pod.Spec.TopologySpreadConstraints {
		item := model.TopologySpread{
			MaxSkew:           spread.MaxSkew,
			TopologyKey:       spread.TopologyKey,
			WhenUnsatisfiable: string(spread.WhenUnsatisfiable),
		}
		if spread.LabelSelector != nil {
			item.MatchLabels = spread.LabelSelector.MatchLabels
			item.MatchExpressions = convertLabelRequirements(spread.LabelSelector.MatchExpressions)
		}
		out.TopologySpread = append(out.TopologySpread, item)
	}
	for _, vol := range pod.Spec.Volumes {
		item := model.Volume{Name: vol.Name}
		if vol.EmptyDir != nil {
			item.EmptyDir = true
		}
		if vol.HostPath != nil {
			item.HostPath = true
		}
		if vol.PersistentVolumeClaim != nil {
			item.ClaimName = vol.PersistentVolumeClaim.ClaimName
		}
		if item.EmptyDir || item.HostPath || item.ClaimName != "" {
			out.Volumes = append(out.Volumes, item)
		}
	}
	return out
}

func convertPDB(pdb policyv1.PodDisruptionBudget) model.PDB {
	out := model.PDB{
		Namespace: pdb.Namespace,
		Name:      pdb.Name,
	}
	if pdb.Spec.Selector != nil {
		out.Selector = &model.LabelSelector{
			MatchLabels:      pdb.Spec.Selector.MatchLabels,
			MatchExpressions: convertLabelRequirements(pdb.Spec.Selector.MatchExpressions),
		}
	}
	if pdb.Spec.MinAvailable != nil {
		out.MinAvailable = pdb.Spec.MinAvailable.String()
	}
	if pdb.Spec.MaxUnavailable != nil {
		out.MaxUnavailable = pdb.Spec.MaxUnavailable.String()
	}
	if pdb.Spec.UnhealthyPodEvictionPolicy != nil {
		out.UnhealthyPodEvictionPolicy = string(*pdb.Spec.UnhealthyPodEvictionPolicy)
	}
	allowed := pdb.Status.DisruptionsAllowed
	out.StatusDisruptionsAllowed = &allowed
	return out
}

func convertPV(pv corev1.PersistentVolume) model.PV {
	out := model.PV{Name: pv.Name}
	if pv.Spec.NodeAffinity != nil && pv.Spec.NodeAffinity.Required != nil {
		for _, term := range pv.Spec.NodeAffinity.Required.NodeSelectorTerms {
			out.NodeAffinity = append(out.NodeAffinity, convertNodeTerm(term))
		}
	}
	return out
}

func convertDeployment(item appsv1.Deployment) model.Controller {
	replicas := int32(1)
	if item.Spec.Replicas != nil {
		replicas = *item.Spec.Replicas
	}
	return model.Controller{
		Kind:        "Deployment",
		Namespace:   item.Namespace,
		Name:        item.Name,
		Replicas:    replicas,
		Labels:      item.Labels,
		Annotations: item.Annotations,
	}
}

func convertStatefulSet(item appsv1.StatefulSet) model.Controller {
	replicas := int32(1)
	if item.Spec.Replicas != nil {
		replicas = *item.Spec.Replicas
	}
	return model.Controller{
		Kind:        "StatefulSet",
		Namespace:   item.Namespace,
		Name:        item.Name,
		Replicas:    replicas,
		Labels:      item.Labels,
		Annotations: item.Annotations,
	}
}

func convertReplicaSet(item appsv1.ReplicaSet) model.Controller {
	replicas := int32(1)
	if item.Spec.Replicas != nil {
		replicas = *item.Spec.Replicas
	}
	kind, name := controllerOwner(item.OwnerReferences)
	return model.Controller{
		Kind:        "ReplicaSet",
		Namespace:   item.Namespace,
		Name:        item.Name,
		Replicas:    replicas,
		Labels:      item.Labels,
		Annotations: item.Annotations,
		OwnerKind:   kind,
		OwnerName:   name,
	}
}

func convertNodeTerm(term corev1.NodeSelectorTerm) model.NodeSelectorTerm {
	out := model.NodeSelectorTerm{}
	for _, req := range term.MatchExpressions {
		out.MatchExpressions = append(out.MatchExpressions, model.NodeSelectorRequirement{
			Key:      req.Key,
			Operator: string(req.Operator),
			Values:   append([]string(nil), req.Values...),
		})
	}
	for _, req := range term.MatchFields {
		out.MatchFields = append(out.MatchFields, model.NodeSelectorRequirement{
			Key:      req.Key,
			Operator: string(req.Operator),
			Values:   append([]string(nil), req.Values...),
		})
	}
	return out
}

func convertAntiAffinity(term corev1.PodAffinityTerm) model.AntiAffinityTerm {
	out := model.AntiAffinityTerm{
		TopologyKey: term.TopologyKey,
		Namespaces:  append([]string(nil), term.Namespaces...),
	}
	if term.LabelSelector != nil {
		out.MatchLabels = term.LabelSelector.MatchLabels
		out.MatchExpressions = convertLabelRequirements(term.LabelSelector.MatchExpressions)
	}
	if term.NamespaceSelector != nil {
		out.NamespaceSelector = &model.LabelSelector{
			MatchLabels:      term.NamespaceSelector.MatchLabels,
			MatchExpressions: convertLabelRequirements(term.NamespaceSelector.MatchExpressions),
		}
	}
	return out
}

func convertLabelRequirements(reqs []metav1.LabelSelectorRequirement) []model.LabelRequirement {
	var out []model.LabelRequirement
	for _, req := range reqs {
		out = append(out, model.LabelRequirement{
			Key:      req.Key,
			Operator: string(req.Operator),
			Values:   append([]string(nil), req.Values...),
		})
	}
	return out
}

func controllerOwner(refs []metav1.OwnerReference) (string, string) {
	for _, ref := range refs {
		if ref.Controller != nil && *ref.Controller {
			return ref.Kind, ref.Name
		}
	}
	return "", ""
}

func podReady(pod corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func podRequests(pod corev1.Pod) model.Resources {
	var sum model.Resources
	for _, container := range pod.Spec.Containers {
		sum = add(sum, resourcesFromList(container.Resources.Requests))
	}
	var initMax model.Resources
	for _, container := range pod.Spec.InitContainers {
		req := resourcesFromList(container.Resources.Requests)
		if container.RestartPolicy != nil && *container.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			sum = add(sum, req)
			continue
		}
		initMax = maxResources(initMax, req)
	}
	out := maxResources(sum, initMax)
	if pod.Spec.Overhead != nil {
		out = add(out, resourcesFromList(pod.Spec.Overhead))
	}
	return out
}

func resourcesFromList(list corev1.ResourceList) model.Resources {
	var out model.Resources
	if qty, ok := list[corev1.ResourceCPU]; ok {
		out.MilliCPU = qty.MilliValue()
	}
	if qty, ok := list[corev1.ResourceMemory]; ok {
		out.MemoryBytes = qty.Value()
	}
	if qty, ok := list[corev1.ResourceEphemeralStorage]; ok {
		out.EphemeralBytes = qty.Value()
	}
	return out
}

func add(a, b model.Resources) model.Resources {
	return model.Resources{
		MilliCPU:       a.MilliCPU + b.MilliCPU,
		MemoryBytes:    a.MemoryBytes + b.MemoryBytes,
		EphemeralBytes: a.EphemeralBytes + b.EphemeralBytes,
	}
}

func maxResources(a, b model.Resources) model.Resources {
	return model.Resources{
		MilliCPU:       max64(a.MilliCPU, b.MilliCPU),
		MemoryBytes:    max64(a.MemoryBytes, b.MemoryBytes),
		EphemeralBytes: max64(a.EphemeralBytes, b.EphemeralBytes),
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
