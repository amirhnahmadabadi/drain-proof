# Drain Proof

Drain Proof plans a Kubernetes node drain and tells you whether the drain will finish. It reads the cluster, simulates eviction, and returns `BLOCK`, `REVIEW`, or `PROCEED`. It does not cordon nodes, evict pods, or change any object.

Use it before `kubectl drain`, a node-group upgrade, or a question such as "what breaks if this node goes away?"

## What it checks

- PodDisruptionBudgets, including a wave that drains several nodes before replacements are ready
- DaemonSet pods, mirror pods, finished pods, bare pods, and `emptyDir` data
- Quorum for known stateful workloads (`etcd`, `kafka`, `zookeeper`, and others) and for the annotation `drain-proof.dev/quorum`
- Whether each replacement pod has a node that satisfies requests, node selectors, required node affinity, taints, volume node affinity, required pod affinity and anti-affinity, and `DoNotSchedule` topology spread

Every blocked or review finding includes the object name. The plan also prints the `kubectl` commands that show the same facts.

## Install

```bash
go install github.com/amirhnahmadabadi/drain-proof/cmd/drain-proof@latest
```

Or build from a checkout:

```bash
make build
./bin/drain-proof version
```

## Plan a drain

```bash
drain-proof plan --node worker-a
drain-proof plan --nodes worker-a,worker-b --format json
drain-proof rank
drain-proof explain-pdb --namespace shop --name checkout
```

Exit codes for `plan` and `rank`:

| Code | Verdict |
| --- | --- |
| 0 | `PROCEED` |
| 1 | `BLOCK` |
| 2 | `REVIEW` |
| 3 | usage or cluster read error |

Defaults match a practical drain: DaemonSet pods are ignored. `emptyDir` data and bare pods block the plan until you pass `--delete-emptydir-data` or `--force`.

Try the fixtures without a cluster:

```bash
drain-proof plan --snapshot examples/pdb-blocks-drain.json --node worker-a
drain-proof plan --snapshot examples/local-volume.json --node worker-a
```

Both fixtures exit `1` with verdict `BLOCK`.

## MCP server

```bash
drain-proof mcp
```

Cursor or Claude Desktop:

```json
{
  "mcpServers": {
    "drain-proof": {
      "command": "drain-proof",
      "args": ["mcp"]
    }
  }
}
```

Tools, all read-only:

| Tool | Purpose |
| --- | --- |
| `plan_node_drain` | Simulate draining one node |
| `plan_drain_wave` | Simulate draining several nodes before replacements are ready |
| `rank_drain_risk` | Rank every node by drain verdict |
| `explain_pdb` | Show healthy pods and disruptions allowed for one budget |
| `list_nodes` | List node readiness and pod counts |

The prompt `before_node_upgrade` asks the client to plan the drain and stop on `BLOCK`.

To point the server at a fixture:

```bash
drain-proof mcp --snapshot examples/pdb-blocks-drain.json
```

## Permissions

The process uses the current kubeconfig. A read-only role is in [`deploy/rbac.yaml`](deploy/rbac.yaml). The role can list nodes, pods, volumes, disruption budgets, and workload controllers. It cannot read Secrets and cannot write.

```bash
drain-proof dump --output cluster-snapshot.json
```

`dump` writes the same snapshot the planner uses. The file contains object names, labels, and resource requests. It does not contain Secret values.

## Quorum annotation

A StatefulSet or Deployment can declare its own quorum:

```yaml
metadata:
  annotations:
    drain-proof.dev/quorum: majority
```

An integer, such as `"2"`, sets the minimum number of ready members that must remain outside the drained nodes.

Without the annotation, a StatefulSet with at least three replicas is treated as a quorum workload when its name or `app` label is one of: `etcd`, `zookeeper`, `kafka`, `consul`, `nats`, `cockroach`, `cockroachdb`, `tikv`, `mongodb`.

## Limits

The planner is a decision aid. It does not run the Kubernetes scheduler. It does not model scheduler plugins, preemption, device plugins, preferred affinity, admission webhooks, or replacement startup time. A `PROCEED` verdict means the modeled checks found no blocker.

PodDisruptionBudget math uses the current pods. If `status.disruptionsAllowed` disagrees, the plan says so and uses the pod count.

Pod requests include regular containers, native sidecar containers, the largest init container, and pod overhead.

Namespace labels are not loaded. A pod affinity or anti-affinity `namespaceSelector` is reported as a review item and treated as matching every namespace.

## Development

```bash
make test
make vet
make build
```

## License

Apache License 2.0. See [LICENSE](LICENSE).
