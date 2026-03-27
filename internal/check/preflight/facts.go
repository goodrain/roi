package preflight

// HostFacts stores host-level observations gathered during preflight.
type HostFacts struct {
	Name            string
	Address         string
	InternalAddress string
}
