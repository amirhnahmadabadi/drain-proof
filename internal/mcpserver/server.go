// Package mcpserver exposes Drain Proof as read-only MCP tools.
package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/amirhnahmadabadi/drain-proof/internal/analyze"
	"github.com/amirhnahmadabadi/drain-proof/internal/kube"
	"github.com/amirhnahmadabadi/drain-proof/internal/model"
	"github.com/amirhnahmadabadi/drain-proof/internal/snapshot"
)

const Version = "0.1.0"

// Config selects the cluster or an offline snapshot.
type Config struct {
	Kubeconfig string
	Context    string
	Snapshot   string
	Timeout    time.Duration
}

// New builds the MCP server.
func New(cfg Config) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "drain-proof",
		Version: Version,
	}, nil)

	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "plan_node_drain",
		Description: "Simulate draining one Kubernetes node. Returns BLOCK, REVIEW, or PROCEED with PodDisruptionBudget, quorum, and reschedule evidence. Does not cordon or evict.",
		Annotations: readOnly,
	}, planNode(cfg))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "plan_drain_wave",
		Description: "Simulate draining several nodes before their replacement pods are ready. Use this for a node-group upgrade wave. Does not cordon or evict.",
		Annotations: readOnly,
	}, planWave(cfg))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "rank_drain_risk",
		Description: "Plan a drain for every node and rank nodes from blocked to clear. Does not cordon or evict.",
		Annotations: readOnly,
	}, rankNodes(cfg))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "explain_pdb",
		Description: "Explain one PodDisruptionBudget: matched pods, healthy count, desired healthy count, and disruptions allowed.",
		Annotations: readOnly,
	}, explainPDB(cfg))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_nodes",
		Description: "List nodes with readiness, schedulability, and the number of pods on each node.",
		Annotations: readOnly,
	}, listNodes(cfg))

	server.AddPrompt(&mcp.Prompt{
		Name:        "before_node_upgrade",
		Description: "Plan a drain before upgrading or removing a node.",
		Arguments: []*mcp.PromptArgument{{
			Name:        "node",
			Description: "Node name",
			Required:    true,
		}},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		node := ""
		if req.Params != nil {
			node = req.Params.Arguments["node"]
		}
		return &mcp.GetPromptResult{
			Description: "Plan a node drain before changing the node.",
			Messages: []*mcp.PromptMessage{{
				Role: "user",
				Content: &mcp.TextContent{Text: fmt.Sprintf(
					"Call plan_node_drain for node %q. If the verdict is BLOCK, do not drain. If the verdict is REVIEW, list each review finding before any change. Use the reproducers to confirm the same facts with kubectl.",
					node,
				)},
			}},
		}, nil
	})

	return server
}

type planInput struct {
	Node               string `json:"node" jsonschema:"node name to simulate draining"`
	IgnoreDaemonSets   *bool  `json:"ignoreDaemonSets,omitempty" jsonschema:"ignore DaemonSet pods, default true"`
	DeleteEmptyDirData *bool  `json:"deleteEmptyDirData,omitempty" jsonschema:"allow deletion of emptyDir data, default false"`
	Force              *bool  `json:"force,omitempty" jsonschema:"allow deletion of pods without a controller, default false"`
}

type waveInput struct {
	Nodes              []string `json:"nodes" jsonschema:"node names drained together before replacements become ready"`
	IgnoreDaemonSets   *bool    `json:"ignoreDaemonSets,omitempty" jsonschema:"ignore DaemonSet pods, default true"`
	DeleteEmptyDirData *bool    `json:"deleteEmptyDirData,omitempty" jsonschema:"allow deletion of emptyDir data, default false"`
	Force              *bool    `json:"force,omitempty" jsonschema:"allow deletion of pods without a controller, default false"`
}

type pdbInput struct {
	Namespace string `json:"namespace" jsonschema:"namespace of the PodDisruptionBudget"`
	Name      string `json:"name" jsonschema:"name of the PodDisruptionBudget"`
}

type emptyInput struct{}

type nodeSummary struct {
	Name          string `json:"name"`
	Ready         bool   `json:"ready"`
	Unschedulable bool   `json:"unschedulable"`
	Pods          int    `json:"pods"`
}

type rankItem struct {
	Node    string `json:"node"`
	Verdict string `json:"verdict"`
	Summary string `json:"summary"`
	Blocks  int    `json:"blocks"`
	Reviews int    `json:"reviews"`
}

type pdbExplanation struct {
	Namespace          string   `json:"namespace"`
	Name               string   `json:"name"`
	MinAvailable       string   `json:"minAvailable,omitempty"`
	MaxUnavailable     string   `json:"maxUnavailable,omitempty"`
	ExpectedPods       int      `json:"expectedPods"`
	HealthyPods        int      `json:"healthyPods"`
	DisruptionsAllowed int      `json:"disruptionsAllowed"`
	Pods               []string `json:"pods"`
	Note               string   `json:"note,omitempty"`
}

func planNode(cfg Config) func(context.Context, *mcp.CallToolRequest, planInput) (*mcp.CallToolResult, analyze.Report, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in planInput) (*mcp.CallToolResult, analyze.Report, error) {
		if strings.TrimSpace(in.Node) == "" {
			return nil, analyze.Report{}, fmt.Errorf("node is required")
		}
		snap, err := load(ctx, cfg)
		if err != nil {
			return nil, analyze.Report{}, err
		}
		report, err := analyze.Plan(snap, options([]string{in.Node}, in.IgnoreDaemonSets, in.DeleteEmptyDirData, in.Force))
		return nil, report, err
	}
}

func planWave(cfg Config) func(context.Context, *mcp.CallToolRequest, waveInput) (*mcp.CallToolResult, analyze.Report, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in waveInput) (*mcp.CallToolResult, analyze.Report, error) {
		if len(in.Nodes) == 0 {
			return nil, analyze.Report{}, fmt.Errorf("nodes is required")
		}
		snap, err := load(ctx, cfg)
		if err != nil {
			return nil, analyze.Report{}, err
		}
		report, err := analyze.Plan(snap, options(in.Nodes, in.IgnoreDaemonSets, in.DeleteEmptyDirData, in.Force))
		return nil, report, err
	}
}

func rankNodes(cfg Config) func(context.Context, *mcp.CallToolRequest, emptyInput) (*mcp.CallToolResult, map[string]any, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, map[string]any, error) {
		snap, err := load(ctx, cfg)
		if err != nil {
			return nil, nil, err
		}
		items := make([]rankItem, 0, len(snap.Nodes))
		for _, node := range snap.Nodes {
			report, err := analyze.Plan(snap, analyze.DefaultOptions([]string{node.Name}))
			if err != nil {
				return nil, nil, err
			}
			item := rankItem{Node: node.Name, Verdict: report.Verdict, Summary: report.Summary}
			for _, finding := range report.Findings {
				switch finding.Severity {
				case analyze.SeverityBlock:
					item.Blocks++
				case analyze.SeverityReview:
					item.Reviews++
				}
			}
			items = append(items, item)
		}
		sort.Slice(items, func(i, j int) bool {
			if rankWeight(items[i].Verdict) != rankWeight(items[j].Verdict) {
				return rankWeight(items[i].Verdict) < rankWeight(items[j].Verdict)
			}
			return items[i].Node < items[j].Node
		})
		return nil, map[string]any{"nodes": items}, nil
	}
}

func explainPDB(cfg Config) func(context.Context, *mcp.CallToolRequest, pdbInput) (*mcp.CallToolResult, pdbExplanation, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in pdbInput) (*mcp.CallToolResult, pdbExplanation, error) {
		if in.Namespace == "" || in.Name == "" {
			return nil, pdbExplanation{}, fmt.Errorf("namespace and name are required")
		}
		snap, err := load(ctx, cfg)
		if err != nil {
			return nil, pdbExplanation{}, err
		}
		explanation, err := analyze.ExplainPDB(snap, in.Namespace, in.Name)
		if err != nil {
			return nil, pdbExplanation{}, err
		}
		return nil, pdbExplanation{
			Namespace:          explanation.Namespace,
			Name:               explanation.Name,
			MinAvailable:       explanation.MinAvailable,
			MaxUnavailable:     explanation.MaxUnavailable,
			ExpectedPods:       explanation.ExpectedPods,
			HealthyPods:        explanation.HealthyPods,
			DisruptionsAllowed: explanation.DisruptionsAllowed,
			Pods:               explanation.Pods,
			Note:               explanation.Note,
		}, nil
	}
}

func listNodes(cfg Config) func(context.Context, *mcp.CallToolRequest, emptyInput) (*mcp.CallToolResult, map[string]any, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, map[string]any, error) {
		snap, err := load(ctx, cfg)
		if err != nil {
			return nil, nil, err
		}
		counts := map[string]int{}
		for _, pod := range snap.Pods {
			if pod.Node != "" && pod.Phase != "Succeeded" && pod.Phase != "Failed" {
				counts[pod.Node]++
			}
		}
		nodes := make([]nodeSummary, 0, len(snap.Nodes))
		for _, node := range snap.Nodes {
			nodes = append(nodes, nodeSummary{
				Name:          node.Name,
				Ready:         node.Ready,
				Unschedulable: node.Unschedulable,
				Pods:          counts[node.Name],
			})
		}
		sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })
		return nil, map[string]any{"nodes": nodes}, nil
	}
}

func load(ctx context.Context, cfg Config) (model.Snapshot, error) {
	if cfg.Snapshot != "" {
		return snapshot.LoadFile(cfg.Snapshot)
	}
	return kube.Load(ctx, kube.ClientConfig{
		Kubeconfig: cfg.Kubeconfig,
		Context:    cfg.Context,
		Timeout:    cfg.Timeout,
	})
}

func options(nodes []string, ignore, deleteData, force *bool) analyze.Options {
	opts := analyze.DefaultOptions(nodes)
	if ignore != nil {
		opts.IgnoreDaemonSets = *ignore
	}
	if deleteData != nil {
		opts.DeleteEmptyDirData = *deleteData
	}
	if force != nil {
		opts.Force = *force
	}
	return opts
}

func rankWeight(verdict string) int {
	switch verdict {
	case analyze.VerdictBlock:
		return 0
	case analyze.VerdictReview:
		return 1
	default:
		return 2
	}
}
