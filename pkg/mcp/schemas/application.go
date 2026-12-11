package schemas

func stringArray(description string) map[string]interface{} {
	return map[string]interface{}{
		"type":        "array",
		"description": description,
		"items":       map[string]interface{}{"type": "string"},
	}
}

func routesSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"description": "Map of service name to its route (the shipyard.route label value, e.g. \"/\" or \"/api\"). " +
			"Only routes to set: the plan's routes come from the compose file and already apply, and sending one back " +
			"duplicates it. A route set here replaces the service's compose route rather than adding one, so moving the " +
			"service on \"/\" to another path leaves the app's URL returning 404. To pick the main route, pass one of the " +
			"plan's route_candidates with \"/\"",
		"additionalProperties": map[string]interface{}{"type": "string"},
	}
}

func envSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "array",
		"description": "Variables to set. Ask the user for each value; values are sent to Shipyard and never " +
			"returned in the result. kind=runtime (default) sets a secret, kind=build_arg a build arg",
		"items": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name":  map[string]interface{}{"type": "string", "description": "Variable name"},
				"value": map[string]interface{}{"type": "string", "description": "Variable value"},
				"kind": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"runtime", "build_arg"},
					"description": "runtime (default) or build_arg, as the plan's env list says",
				},
				"hidden": map[string]interface{}{"type": "boolean", "description": "Mask the value in API responses"},
				"services": stringArray("Services the variable reaches: the plan's services for it, or [] when the plan lists " +
					"none (a variable the compose file interpolates, set for the whole app). Without them a value reaches " +
					"every service, so they are required"),
			},
			"required": []string{"name", "value", "services"},
		},
	}
}

// helmValuesSchema is a Helm code repo's values override. update adds how to
// keep or clear one already stored. One plain type, as for routes: a stored
// override is cleared with clear_helm_values, not a null value.
func helmValuesSchema(update bool) map[string]interface{} {
	description := "HELM code repo only: Helm values this app sets for the repo's release, as a JSON object. " +
		"Merged above the values in the repo's .shipyard/helm.yml and below the image tags Shipyard sets, so the " +
		"repo itself is unchanged and still runs on its own. Use it in a multi-repo app to turn off a service the " +
		"repo bundles, e.g. {\"postgres\": {\"enabled\": false}}; it works only for what the chart exposes as a " +
		"value. Not for secrets: values are stored and returned in plain text, so use env vars for them"
	if update {
		description += ". Replaces the app's current override for the repo whole; omit it to keep the current one, " +
			"or use clear_helm_values to remove it. New PR environments copy it when they're created; open ones " +
			"keep the values they started with"
	} else {
		description += ". Applies to this code repo only, not to helm_repos"
	}
	return map[string]interface{}{
		"type":        "object",
		"description": description,
	}
}

func sourceTypeSchema(description string) map[string]interface{} {
	return map[string]interface{}{
		"type": "string",
		"enum": []string{"COMPOSE", "HELM"},
		"description": "COMPOSE (a Docker Compose app) or HELM (a Helm chart app configured by .shipyard/helm.yml in " +
			"this repo). " + description,
	}
}

// PlanApplicationSchema is the input for plan_application.
func PlanApplicationSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"repo":        map[string]interface{}{"type": "string", "description": "GitHub repo as owner/name"},
			"branch":      map[string]interface{}{"type": "string", "description": "Branch to build, already pushed"},
			"source_type": sourceTypeSchema("Omit to plan the compose file, or the repo's .shipyard/helm.yml when the branch has no compose file"),
		},
		"required": []string{"repo", "branch"},
	}
}

// CreateApplicationSchema is the input for create_application.
func CreateApplicationSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"repo":     map[string]interface{}{"type": "string", "description": "GitHub repo as owner/name. Required unless code_repos is given"},
			"branch":   map[string]interface{}{"type": "string", "description": "Branch to build, already pushed. Required unless code_repos is given"},
			"app_name": map[string]interface{}{"type": "string", "description": "Application name, unique in the org: pass the plan's app_name unless the user chose another (defaults to <repo>-<branch>, the first code repo's with code_repos)"},
			"services": stringArray("Compose services to enable, at least one for a Compose app: the plan's services with " +
				"enabled_by_default, plus any the user turns on. None for a Helm chart app"),
			"source_type": sourceTypeSchema("Pass the plan's source_type; omitted means COMPOSE"),
			"helm_repos": map[string]interface{}{
				"type":     "array",
				"maxItems": 10,
				"description": "HELM only: the plan's repos other than the code repo (repo above): the chart repo " +
					"(chart.repo) and values files repos (valuesFiles[].repo) .shipyard/helm.yml reads, each with the " +
					"branch the plan suggests. A build checks one out at the code repo's branch when it has a branch of " +
					"that name, else at the branch given here",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"repo":   map[string]interface{}{"type": "string", "description": "GitHub repo as owner/name"},
						"branch": map[string]interface{}{"type": "string", "description": "Branch, e.g. the repo's default branch"},
					},
					"required": []string{"repo", "branch"},
				},
			},
			"visitors": stringArray("GitHub logins who may open the environment. Required with an org API token " +
				"(next_step visitors_required); with a user token the caller is added"),
			"selected_profiles": stringArray("Compose profiles to turn on: each enabled service whose enabled_by_default " +
				"is false needs one of its profiles here"),
			"routes": routesSchema(),
			"env":    envSchema(),
			"head_sha": map[string]interface{}{
				"type":        "string",
				"description": "head_sha from plan_application, so Shipyard builds the commit the user confirmed and refuses a plan that went stale",
			},
			"compose_filename": map[string]interface{}{
				"type":        "string",
				"description": "Compose file path, when the plan's compose_file is not the default",
			},
			"helm_values": helmValuesSchema(false),
			"code_repos": map[string]interface{}{
				"type":     "array",
				"maxItems": 11,
				"description": "HELM only, in place of repo, branch and helm_values: a Helm app with several code repos, " +
					"each with its own .shipyard/helm.yml and Helm release. The planned repo comes first (head_sha is its " +
					"commit), then the plan's other repos with role code, each with its branch. The chart and values " +
					"files repos still go in helm_repos. Leave it out for a single code repo",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"repo": map[string]interface{}{"type": "string", "description": "GitHub repo as owner/name; " +
							"after the first, a bare name means the first entry's owner"},
						"branch":      map[string]interface{}{"type": "string", "description": "Branch to build, already pushed"},
						"helm_values": helmValuesSchema(false),
					},
					"required": []string{"repo", "branch"},
				},
			},
		},
		// repo and branch, unless code_repos replaces them
		"required": []string{"head_sha"},
	}
}

// UpdateApplicationSchema is the input for update_application.
func UpdateApplicationSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"application_id": map[string]interface{}{"type": "string", "description": "Application UUID"},
			"projects": map[string]interface{}{
				"type":        "array",
				"description": "Repos to change or add. Only the fields given change; repos left out are kept",
				"items": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"repo":             map[string]interface{}{"type": "string", "description": "Repo name, or owner/name to add a repo"},
						"branch":           map[string]interface{}{"type": "string", "description": "Branch"},
						"services":         stringArray("Compose services to enable"),
						"routes":           routesSchema(),
						"compose_filename": map[string]interface{}{"type": "string", "description": "Compose file path"},
						"remove_routes":    stringArray("Services whose route to remove, which puts back the route from the compose file"),
						"selected_profiles": stringArray("Compose profiles to turn on: each enabled service whose " +
							"enabled_by_default is false needs one of its profiles here"),
						"helm_values": helmValuesSchema(true),
						"helm_code_repo": map[string]interface{}{
							"type": "boolean",
							"description": "HELM app only: true makes the repo a code repo, with its own " +
								".shipyard/helm.yml and Helm release (add one with owner/name and a branch); false makes it " +
								"no longer one. When any entry sends true, every code repo not sent with true stops being " +
								"one: to add a code repo and keep the current ones, send each current code repo with " +
								"helm_code_repo true too. Omit to leave the marking alone",
						},
						"clear_helm_values": map[string]interface{}{
							"type": "boolean",
							"description": "HELM code repo only: true removes the app's Helm values override for the repo, " +
								"so the release gets only its .shipyard/helm.yml values. Not with helm_values",
						},
					},
					"required": []string{"repo"},
				},
			},
			"remove_repos": stringArray("Bare repo names to unlink, as the app links them (not owner/name)"),
		},
		"required": []string{"application_id"},
	}
}
