package resources

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/mcp/validation"
	"github.com/shipyard/shipyard-cli/pkg/services/logs"
)

// LogsResource handles logs as MCP resources
type LogsResource struct {
	client      client.Client
	logsService *logs.LogsManager
	uriPattern  *regexp.Regexp
}

// NewLogsResource creates a new logs resource
func NewLogsResource(client client.Client) *LogsResource {
	return &LogsResource{
		client:      client,
		logsService: logs.NewLogsManager(client),
		// The service may carry a kind qualifier, as a path segment
		// (logs://env/deployment/cache) or escaped (deployment%2Fcache).
		uriPattern: regexp.MustCompile(
			`^logs://([^/?]+)/((?:(?:deployment|statefulset|job|daemonset|pod|backing)/)?[^/?]+)(?:\?(.+))?$`),
	}
}

// Definition returns the resource template definition for MCP
func (r *LogsResource) Definition() ResourceDefinition {
	return ResourceDefinition{
		URI:         "logs://{environment_id}/{service_name}",
		Name:        "Service Logs",
		Description: "Get logs from a service in an environment. URI format: logs://{environment_id}/{service_name}?tail=100",
		MimeType:    "text/plain",
		Metadata: map[string]interface{}{
			"parameters": map[string]interface{}{
				"tail": map[string]interface{}{
					"type":        "integer",
					"description": "Number of lines from the end of the logs to show",
					"default":     100,
				},
			},
		},
	}
}

// GetContent returns a reader for the logs
func (r *LogsResource) GetContent(ctx context.Context, uri string) (io.Reader, string, error) {
	// Parse the URI
	environmentID, serviceName, queryParams, err := r.parseURI(uri)
	if err != nil {
		return nil, "", err
	}

	// Parse query parameters
	tailLines := int64(100)

	if queryParams != "" {
		params := parseQueryParams(queryParams)
		if val, exists := params["tail"]; exists {
			if parsed, err := strconv.ParseInt(val, 10, 64); err == nil {
				tailLines = parsed
			}
		}
	}

	// Create logs request
	req := logs.GetLogsRequest{
		EnvironmentID: environmentID,
		ServiceName:   serviceName,
		Follow:        false,
		TailLines:     tailLines,
	}

	// Get logs reader
	reader, err := r.logsService.GetLogsReader(ctx, req)
	if err != nil {
		return nil, "", fmt.Errorf("failed to get logs: %w", err)
	}

	return reader, "text/plain", nil
}

// IsAvailable checks if the resource is available at the given URI
func (r *LogsResource) IsAvailable(ctx context.Context, uri string) bool {
	// Only the URI's shape: reading it finds the service, and says why when it
	// can't. Finding it here would fetch the environment's kubeconfig twice.
	_, _, _, err := r.parseURI(uri)
	return err == nil
}

// parseURI splits logs://{environment_id}/{service_name}?query, unescaping
// the service name, and validates both IDs as the get_logs tool does.
func (r *LogsResource) parseURI(uri string) (envID, serviceName, query string, err error) {
	matches := r.uriPattern.FindStringSubmatch(uri)
	if len(matches) < 3 {
		return "", "", "", fmt.Errorf("invalid logs URI format. Expected: logs://{environment_id}/{service_name}")
	}
	serviceName, err = url.PathUnescape(matches[2])
	if err != nil {
		return "", "", "", fmt.Errorf("invalid service name in logs URI: %w", err)
	}
	if err := validation.ValidateEnvironmentID(matches[1]); err != nil {
		return "", "", "", err
	}
	if err := validation.ValidateServiceName(serviceName); err != nil {
		return "", "", "", err
	}
	return matches[1], serviceName, matches[3], nil
}

// GetResourceTemplate returns the template definition for listing resources
func (r *LogsResource) GetResourceTemplate() ResourceTemplate {
	return ResourceTemplate{
		URITemplate: "logs://{environment_id}/{service_name}",
		Name:        "Service Logs",
		Description: "Get logs from a service in an environment",
		MimeType:    "text/plain",
	}
}

// parseQueryParams parses query string parameters
func parseQueryParams(query string) map[string]string {
	params := make(map[string]string)
	if query == "" {
		return params
	}

	for _, pair := range strings.Split(query, "&") {
		parts := strings.SplitN(pair, "=", 2)
		if len(parts) == 2 {
			params[parts[0]] = parts[1]
		}
	}

	return params
}
