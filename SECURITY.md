# Security

Drain Proof is read-only. It lists Kubernetes objects and returns a drain plan. It does not cordon, evict, or patch resources.

The snapshot and the plan include object names, labels, node names, and resource requests. They do not include Secret values. Treat a dumped snapshot as cluster metadata.

Report a vulnerability by opening a private security advisory on the GitHub repository.
