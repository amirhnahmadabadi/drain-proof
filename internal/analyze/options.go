package analyze

// Options control how a drain is simulated. Defaults match a practical
// kubectl drain: DaemonSet pods are ignored, local emptyDir data is kept,
// and bare pods block the drain.
type Options struct {
	Nodes              []string
	IgnoreDaemonSets   bool
	DeleteEmptyDirData bool
	Force              bool
}

// DefaultOptions returns the options used when the caller omits flags.
func DefaultOptions(nodes []string) Options {
	return Options{
		Nodes:            nodes,
		IgnoreDaemonSets: true,
	}
}
