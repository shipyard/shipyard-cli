package tools

import (
	"strings"

	"github.com/shipyard/shipyard-cli/pkg/client"
)

// NewHostedTool builds the tool a hosted server offers under name, using c for
// every API call. It returns nil for a tool HostedToolScopes doesn't list.
func NewHostedTool(c client.Client, name string) Tool {
	if _, ok := HostedToolScopes[name]; !ok {
		return nil
	}
	switch name {
	case "plan_application", "create_application", "update_application":
		return newHostedApplicationTool(c, name)
	case "get_environments":
		return NewEnvironmentTool(c, name)
	case "get_environment":
		return withoutCLINote{NewEnvironmentTool(c, name)}
	case "get_build_history", "get_failure_details", "get_build_logs":
		return NewExtendedTool(c, name)
	}
	return nil
}

// withoutCLINote is get_environment as the hosted server offers it: without
// the instruction to run the shipyard CLI, which its client may not have.
type withoutCLINote struct {
	*EnvironmentTool
}

func (t withoutCLINote) Definition() ToolDefinition {
	def := t.EnvironmentTool.Definition()
	def.Description = strings.Replace(def.Description, getEnvironmentCLINote, "", 1)
	return def
}
