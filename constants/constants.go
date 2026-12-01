package constants

const (
	GroupEnvironments = "env"
)

// NoDefaultConfigAnnotation marks a command that must never create the
// default config file: one run by another program (telepresence's daemon
// runs the credential plugin), where a missing config is an error to report.
const NoDefaultConfigAnnotation = "shipyard.no-default-config"
