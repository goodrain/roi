package install

type ConfigDiff struct {
	NewNodes      []string
	ExistingNodes []string
	RemovedNodes  []string
}

type PlanMode string

const (
	PlanInstall PlanMode = "install"
	PlanResume  PlanMode = "resume"
	PlanExpand  PlanMode = "expand"
	PlanPrune   PlanMode = "prune"
	PlanMixed   PlanMode = "mixed"
	PlanBlocked PlanMode = "blocked"
)

type PlanItem struct {
	Action string
	Nodes  []string
	Risk   string
	Reason string
}

type ExecutionPlan struct {
	Mode     PlanMode
	Items    []PlanItem
	Warnings []string
	Blockers []string
}
