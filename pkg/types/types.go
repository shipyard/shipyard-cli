package types

type Service struct {
	Name          string   `json:"name"`
	Ports         []string `json:"ports"`
	SanitizedName string   `json:"sanitized_name"`
	URL           string   `json:"url"`

	// The fields below are set only for services found in the environment's
	// namespace rather than in core's list: a Helm chart's workloads, and the
	// backing services (AWS emulator, preview databases) of either kind of app.

	// Kind is the workload's kind, such as Deployment or StatefulSet.
	Kind string `json:"kind,omitempty"`
	// Backing marks a backing service Shipyard runs for the app.
	Backing bool `json:"backing,omitempty"`
	// Selector is the label selector for the service's pods. Empty with an
	// empty Workload means a Compose service, found by its component label.
	Selector string `json:"-"`
	// Workload, when set, keeps only the pods (of those Selector matches)
	// whose owning workload has this name.
	Workload string `json:"-"`
}

type Environment struct {
	ID         string                `json:"id"`
	Attributes EnvironmentAttributes `json:"attributes"`
}

type Project struct {
	PullRequestNumber int    `json:"pull_request_number"`
	RepoName          string `json:"repo_name"`
	Branch            string `json:"branch"`
}

type EnvironmentAttributes struct {
	Name        string    `json:"name"`
	URL         string    `json:"url"`
	Ready       bool      `json:"ready"`
	BypassToken string    `json:"bypass_token"`
	Projects    []Project `json:"projects"`
	Services    []Service `json:"services"`
	// SourceType is COMPOSE, K8S or HELM (a Helm chart app); empty from an
	// older Shipyard.
	SourceType string `json:"source_type"`
}

// SourceHelm is the SourceType of a Helm chart app.
const SourceHelm = "HELM"

type Volume struct {
	Attributes VolumeAttributes `json:"attributes"`
	ID         string           `json:"id"`
	Type       string           `json:"type"`
}

type VolumeAttributes struct {
	ComposePath      string `json:"compose_path"`
	RemoteComposeURL string `json:"remote_compose_url"`
	Name             string `json:"volume_name"`
	ServiceName      string `json:"service_name"`
	VolumePath       string `json:"volume_path"`
}

type Snapshot struct {
	Attributes SnapshotAttributes `json:"attributes"`
	ID         string             `json:"id"`
	Type       string             `json:"type"`
}

type SnapshotAttributes struct {
	CreatedAt          string `json:"created_at"`
	FromSnapshotNumber int    `json:"from_snapshot_number"`
	SequenceNumber     int    `json:"sequence_number"`
	Status             string `json:"status"`
	TotalSize          int    `json:"total_size"`
}
