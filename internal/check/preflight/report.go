package preflight

// Finding represents a single preflight result entry.
type Finding struct {
	Code    string
	Host    string
	Message string
}

// Report captures the result of a prepare run.
type Report struct {
	Blockers             []Finding
	RemediableBlockers   []Finding
	Warnings             []Finding
	Infos                []Finding
	AutoRemediated       []Finding
	VerificationFailures []Finding
}

// NewReport creates an empty preflight report.
func NewReport() *Report {
	return &Report{
		Blockers:             make([]Finding, 0),
		RemediableBlockers:   make([]Finding, 0),
		Warnings:             make([]Finding, 0),
		Infos:                make([]Finding, 0),
		AutoRemediated:       make([]Finding, 0),
		VerificationFailures: make([]Finding, 0),
	}
}

// AddBlocker appends a non-remediable blocking finding.
func (r *Report) AddBlocker(code, host, message string) {
	r.Blockers = append(r.Blockers, Finding{Code: code, Host: host, Message: message})
}

// AddRemediableBlocker appends a blocking finding that may be auto-fixed.
func (r *Report) AddRemediableBlocker(code, host, message string) {
	r.RemediableBlockers = append(r.RemediableBlockers, Finding{Code: code, Host: host, Message: message})
}

// AddWarning appends a warning finding.
func (r *Report) AddWarning(code, host, message string) {
	r.Warnings = append(r.Warnings, Finding{Code: code, Host: host, Message: message})
}

// AddInfo appends an informational finding.
func (r *Report) AddInfo(code, host, message string) {
	r.Infos = append(r.Infos, Finding{Code: code, Host: host, Message: message})
}

// AddAutoRemediated appends a remediation result.
func (r *Report) AddAutoRemediated(code, host, message string) {
	r.AutoRemediated = append(r.AutoRemediated, Finding{Code: code, Host: host, Message: message})
}

// AddVerificationFailure appends a verification failure.
func (r *Report) AddVerificationFailure(code, host, message string) {
	r.VerificationFailures = append(r.VerificationFailures, Finding{Code: code, Host: host, Message: message})
}

// HasBlockers reports whether the report contains any blocking condition.
func (r *Report) HasBlockers() bool {
	return len(r.Blockers) > 0 || len(r.RemediableBlockers) > 0 || len(r.VerificationFailures) > 0
}

// HasHardBlockers reports whether the report contains non-remediable blockers.
func (r *Report) HasHardBlockers() bool {
	return len(r.Blockers) > 0
}
