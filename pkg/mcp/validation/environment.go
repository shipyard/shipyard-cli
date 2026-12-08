package validation

import (
	"fmt"
	"regexp"
	"strings"
)

// TODO: validate UUID format using "github.com/google/uuid" package
// validateEnvironmentID validates that an environment ID has the expected format
func ValidateEnvironmentID(id string) error {
	return validateID("environment_id", "my-environment-123", id)
}

// ValidateApplicationID validates an application ID with the environment ID rules.
func ValidateApplicationID(id string) error {
	return validateID("application_id", "0b6c5a2e-3f1d-4c8e-9a7b-2d4e6f8a1c3b", id)
}

func validateID(field, example, id string) error {
	if id == "" {
		return fmt.Errorf("%s is required. Example: '%s'", field, example)
	}

	// IDs should be non-empty strings with reasonable length
	if len(id) < 3 {
		return fmt.Errorf("%s too short (minimum 3 characters). Provided: '%s'", field, id)
	}

	if len(id) > 100 {
		return fmt.Errorf("%s too long (maximum 100 characters). Provided length: %d", field, len(id))
	}

	// Check for invalid characters (allow alphanumeric, hyphens, underscores)
	validID := regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	if !validID.MatchString(id) {
		return fmt.Errorf("%s '%s' contains invalid characters. Only alphanumeric characters, hyphens (-), and underscores (_) are allowed", field, id)
	}

	return nil
}

// ValidateServiceName validates service name format
func ValidateServiceName(name string) error {
	if name == "" {
		return fmt.Errorf("service_name is required. Example: 'web', 'api', 'database'")
	}

	if len(name) < 1 {
		return fmt.Errorf("service_name cannot be empty")
	}

	if len(name) > maxServiceNameLength {
		return fmt.Errorf("service_name '%s' too long (maximum %d characters). Provided length: %d",
			name, maxServiceNameLength, len(name))
	}

	object := name
	if _, after, qualified := strings.Cut(name, "/"); qualified {
		object = after
	}
	if len(object) > maxObjectNameLength {
		return fmt.Errorf("service_name '%s' too long: the name after any kind may have at most %d characters",
			name, maxObjectNameLength)
	}

	if !validServiceName.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("service_name '%s' contains invalid characters. Use a service name of letters, digits, "+
			"hyphens (-), underscores (_) and dots (.), optionally qualified by its kind, as get_services "+
			"lists it, such as deployment/, statefulset/ or backing/ (for example "+
			"'web', 'release.api' or 'backing/preview-postgres')", name)
	}

	return nil
}

// maxServiceNameLength fits a Kubernetes object name (253) and a kind
// qualifier of up to 63 characters and its slash.
const (
	maxObjectNameLength  = 253
	maxServiceNameLength = 63 + 1 + maxObjectNameLength
)

// validServiceName is a Compose service name or a Kubernetes object name, with
// at most one kind qualifier: a Helm chart's workloads and the backing
// services are named so when a bare name is ambiguous. The qualifier is any
// lowercase kind (deployment, statefulset, replicaset, backing, ...), since
// discovery names a pod by whatever kind owns it; a kind nothing has matches
// no service.
var validServiceName = regexp.MustCompile(
	`^([a-z][a-z0-9]{0,62}/)?[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

// ValidateRepoName validates repository name format
func ValidateRepoName(name string) error {
	if name == "" {
		return nil // Optional field
	}

	if len(name) > 200 {
		return fmt.Errorf("repo_name '%s' too long (maximum 200 characters). Provided length: %d", name, len(name))
	}

	// Repository names can contain slashes for org/repo format
	validRepo := regexp.MustCompile(`^[a-zA-Z0-9_.-]+(/[a-zA-Z0-9_.-]+)?$`)
	if !validRepo.MatchString(name) {
		return fmt.Errorf("repo_name '%s' has invalid format. Expected format: 'repo-name' or 'org/repo-name'. Examples: 'my-app', 'acme/web-service'", name)
	}

	return nil
}

// ValidateBranchName validates git branch name format
func ValidateBranchName(name string) error {
	if name == "" {
		return nil // Optional field
	}

	if len(name) > 250 {
		return fmt.Errorf("branch name '%s' too long (maximum 250 characters). Provided length: %d", name, len(name))
	}

	// Branch names have specific git restrictions
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return fmt.Errorf("branch name '%s' cannot start or end with slash. Examples: 'main', 'feature/new-ui', 'bugfix-123'", name)
	}

	if strings.Contains(name, "..") {
		return fmt.Errorf("branch name '%s' cannot contain consecutive dots (..). This is a Git restriction", name)
	}

	// Check for other invalid characters
	invalidChars := regexp.MustCompile(`[\x00-\x1f\x7f ~^:?*\[]`)
	if invalidChars.MatchString(name) {
		return fmt.Errorf("branch name '%s' contains invalid characters. Avoid control characters, spaces, tildes (~), carets (^), colons (:), question marks (?), asterisks (*), and brackets ([])", name)
	}

	return nil
}

// ValidatePagination validates pagination parameters
func ValidatePagination(page, pageSize int) error {
	if page < 0 {
		return fmt.Errorf("page must be non-negative. Provided: %d. Use page >= 1 for pagination", page)
	}

	if page == 0 {
		// Allow 0 as it gets converted to 1 as default
		return nil
	}

	if page > 10000 {
		return fmt.Errorf("page %d too large (maximum 10000). For large datasets, consider filtering results first", page)
	}

	if pageSize < 0 {
		return fmt.Errorf("page_size must be non-negative. Provided: %d. Use page_size >= 1", pageSize)
	}

	if pageSize == 0 {
		// Allow 0 as it gets converted to default
		return nil
	}

	if pageSize > 1000 {
		return fmt.Errorf("page_size %d too large (maximum 1000). Large page sizes may cause timeouts", pageSize)
	}

	return nil
}

// ValidateLogTail validates tail parameter for logs
func ValidateLogTail(tail int) error {
	if tail < 0 {
		return fmt.Errorf("tail must be non-negative. Provided: %d. Use tail >= 0 to show recent log lines", tail)
	}

	if tail > 10000 {
		return fmt.Errorf("tail %d too large (maximum 10000 lines). Large tail values may cause timeouts. Consider using pagination instead", tail)
	}

	return nil
}
