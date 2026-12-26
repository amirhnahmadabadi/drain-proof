// Command drain-proof plans a Kubernetes node drain without changing the cluster.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/amirhnahmadabadi/drain-proof/internal/analyze"
	"github.com/amirhnahmadabadi/drain-proof/internal/kube"
	"github.com/amirhnahmadabadi/drain-proof/internal/mcpserver"
	"github.com/amirhnahmadabadi/drain-proof/internal/model"
	"github.com/amirhnahmadabadi/drain-proof/internal/snapshot"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage())
		return 3
	}
	switch args[0] {
	case "mcp":
		return runMCP(args[1:])
	case "plan":
		return runPlan(args[1:])
	case "explain-pdb":
		return runExplain(args[1:])
	case "rank":
		return runRank(args[1:])
	case "dump":
		return runDump(args[1:])
	case "version":
		fmt.Println(mcpserver.Version)
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(os.Stdout, usage())
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", args[0], usage())
		return 3
	}
}

func usage() string {
	return `drain-proof plans a Kubernetes node drain. It only reads the cluster.

Usage:
  drain-proof mcp [flags]
  drain-proof plan --node NAME [flags]
  drain-proof plan --nodes NAME,NAME [flags]
  drain-proof rank [flags]
  drain-proof explain-pdb --namespace NS --name NAME [flags]
  drain-proof dump --output FILE [flags]
  drain-proof version

Flags:
  --kubeconfig PATH     kubeconfig path
  --context NAME        kubeconfig context
  --snapshot FILE       read a snapshot instead of the cluster
  --timeout DURATION    cluster read timeout (default 30s)
  --format text|json    plan output format (default text)

Plan flags:
  --ignore-daemonsets       ignore DaemonSet pods (default true)
  --delete-emptydir-data    allow emptyDir data loss (default false)
  --force                   allow bare pods to be deleted (default false)

Exit codes for plan and rank:
  0  PROCEED
  1  BLOCK
  2  REVIEW
  3  usage or cluster error
`
}

type commonFlags struct {
	kubeconfig string
	context    string
	snapshot   string
	timeout    time.Duration
	format     string
}

func addCommon(fs *flag.FlagSet, flags *commonFlags) {
	fs.StringVar(&flags.kubeconfig, "kubeconfig", "", "kubeconfig path")
	fs.StringVar(&flags.context, "context", "", "kubeconfig context")
	fs.StringVar(&flags.snapshot, "snapshot", "", "snapshot JSON file")
	fs.DurationVar(&flags.timeout, "timeout", 30*time.Second, "cluster read timeout")
	fs.StringVar(&flags.format, "format", "text", "text or json")
}

func runMCP(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var flags commonFlags
	addCommon(fs, &flags)
	if err := fs.Parse(args); err != nil {
		return 3
	}
	server := mcpserver.New(mcpserver.Config{
		Kubeconfig: flags.kubeconfig,
		Context:    flags.context,
		Snapshot:   flags.snapshot,
		Timeout:    flags.timeout,
	})
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintf(os.Stderr, "mcp server: %v\n", err)
		return 3
	}
	return 0
}

func runPlan(args []string) int {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var flags commonFlags
	addCommon(fs, &flags)
	node := fs.String("node", "", "node name")
	nodes := fs.String("nodes", "", "comma-separated node names")
	ignore := fs.Bool("ignore-daemonsets", true, "ignore DaemonSet pods")
	deleteData := fs.Bool("delete-emptydir-data", false, "allow emptyDir data loss")
	force := fs.Bool("force", false, "allow bare pods")
	if err := fs.Parse(args); err != nil {
		return 3
	}
	selected := splitNodes(*node, *nodes)
	if len(selected) == 0 {
		fmt.Fprintln(os.Stderr, "plan requires --node or --nodes")
		return 3
	}
	snap, err := loadSnapshot(flags)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	report, err := analyze.Plan(snap, analyze.Options{
		Nodes:              selected,
		IgnoreDaemonSets:   *ignore,
		DeleteEmptyDirData: *deleteData,
		Force:              *force,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	if err := writeReport(flags.format, report); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	return analyze.ExitCode(report.Verdict)
}

func runRank(args []string) int {
	fs := flag.NewFlagSet("rank", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var flags commonFlags
	addCommon(fs, &flags)
	if err := fs.Parse(args); err != nil {
		return 3
	}
	snap, err := loadSnapshot(flags)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	worst := analyze.VerdictProceed
	for _, node := range snap.Nodes {
		report, err := analyze.Plan(snap, analyze.DefaultOptions([]string{node.Name}))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 3
		}
		fmt.Printf("%s\t%s\t%s\n", report.Verdict, node.Name, report.Summary)
		if analyze.ExitCode(report.Verdict) > analyze.ExitCode(worst) {
			worst = report.Verdict
		}
	}
	return analyze.ExitCode(worst)
}

func runExplain(args []string) int {
	fs := flag.NewFlagSet("explain-pdb", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var flags commonFlags
	addCommon(fs, &flags)
	namespace := fs.String("namespace", "", "PDB namespace")
	name := fs.String("name", "", "PDB name")
	if err := fs.Parse(args); err != nil {
		return 3
	}
	if *namespace == "" || *name == "" {
		fmt.Fprintln(os.Stderr, "explain-pdb requires --namespace and --name")
		return 3
	}
	snap, err := loadSnapshot(flags)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	explanation, err := analyze.ExplainPDB(snap, *namespace, *name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	encoded, err := json.MarshalIndent(explanation, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	fmt.Println(string(encoded))
	return 0
}

func runDump(args []string) int {
	fs := flag.NewFlagSet("dump", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var flags commonFlags
	addCommon(fs, &flags)
	output := fs.String("output", "", "snapshot output path")
	if err := fs.Parse(args); err != nil {
		return 3
	}
	if *output == "" {
		fmt.Fprintln(os.Stderr, "dump requires --output")
		return 3
	}
	snap, err := kube.Load(context.Background(), kube.ClientConfig{
		Kubeconfig: flags.kubeconfig,
		Context:    flags.context,
		Timeout:    flags.timeout,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	if err := snapshot.WriteFile(*output, snap); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	return 0
}

func loadSnapshot(flags commonFlags) (model.Snapshot, error) {
	if flags.snapshot != "" {
		return snapshot.LoadFile(flags.snapshot)
	}
	return kube.Load(context.Background(), kube.ClientConfig{
		Kubeconfig: flags.kubeconfig,
		Context:    flags.context,
		Timeout:    flags.timeout,
	})
}

func writeReport(format string, report analyze.Report) error {
	switch format {
	case "text", "":
		fmt.Print(analyze.Text(report))
		return nil
	case "json":
		encoded, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(encoded))
		return nil
	default:
		return fmt.Errorf("format must be text or json")
	}
}

func splitNodes(node, nodes string) []string {
	var out []string
	if strings.TrimSpace(node) != "" {
		out = append(out, strings.TrimSpace(node))
	}
	for _, part := range strings.Split(nodes, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
