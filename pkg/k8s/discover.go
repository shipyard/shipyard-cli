package k8s

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/shipyard/shipyard-cli/pkg/types"
)

// Labels Shipyard and Kubernetes put on an environment's pods.
const (
	// infraComponentLabel names a backing service's part: the AWS emulator,
	// a preview database, or the Terraform runner.
	infraComponentLabel = "shipyard.build/infra-component"
	// terraformRunner is the Terraform runner's infraComponentLabel value. Its
	// Job pods are short-lived, so they are never listed as a service.
	terraformRunner = "terraform-runner"
	// podTemplateHashLabel is the suffix a Deployment adds to its ReplicaSets' names.
	podTemplateHashLabel = "pod-template-hash"

	// noExecLabel marks a pod that nobody may open a shell in.
	noExecLabel = "shipyard/no-exec"

	appComponentLabel = "app.kubernetes.io/component"
	appNameLabel      = "app.kubernetes.io/name"
)

// internalPods are the pods Shipyard runs for itself in an environment, by the
// labels it gives them: the Telepresence traffic manager and the overlay
// environments' proxy and request counter. The telepresence label is upstream's,
// so a traffic manager from the customer's own chart is told apart by noExecLabel.
var internalPods = []map[string]string{
	{"telepresence": "manager", noExecLabel: "true"},
	{"shipyard.build/overlay-proxy": "true"},
	{"shipyard.build/overlay-traffic": "true"},
}

// isInternal reports whether Shipyard runs pod for itself.
func isInternal(pod v1.Pod) bool {
	for _, want := range internalPods {
		if labels.SelectorFromSet(want).Matches(labels.Set(pod.Labels)) {
			return true
		}
	}
	return false
}

// Backing service names, the same in every environment namespace.
const (
	AWSEmulatorService     = "aws-emulator"
	PreviewPostgresService = "preview-postgres"
	PreviewMySQLService    = "preview-mysql"
)

// workload is a set of pods that make up one service found in the namespace.
type workload struct {
	svc types.Service
	// aliases are the app.kubernetes.io/component and name labels of its pods.
	aliases map[string]bool
	pods    []v1.Pod
}

// BackingKind is the qualifier of a backing service's name: backing/aws-emulator.
const BackingKind = "backing"

// discover groups an environment's pods into services: one per workload (the
// Deployment, StatefulSet, Job or DaemonSet that owns them, or the bare pod),
// and one per backing service. The Terraform runner and Shipyard's own pods
// (see isInternal) are left out. Two workloads of one name but different kinds stay apart.
func discover(pods []v1.Pod) []workload {
	byKey := map[string]*workload{}
	var order []string
	for _, pod := range pods {
		if pod.Labels[infraComponentLabel] == terraformRunner || isInternal(pod) {
			continue
		}
		svc := serviceOf(pod)
		w, ok := byKey[svc.Workload]
		if !ok {
			w = &workload{svc: svc, aliases: map[string]bool{}}
			byKey[svc.Workload] = w
			order = append(order, svc.Workload)
		}
		w.pods = append(w.pods, pod)
		for _, label := range []string{appComponentLabel, appNameLabel} {
			if v := pod.Labels[label]; v != "" {
				w.aliases[v] = true
			}
		}
	}

	out := make([]workload, 0, len(order))
	for _, key := range order {
		w := byKey[key]
		sortPods(w.pods)
		w.svc.Ports = containerPorts(w.pods[0])
		out = append(out, *w)
	}
	// Workloads first, then backing services, each by name and then kind.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].svc.Backing != out[j].svc.Backing {
			return !out[i].svc.Backing
		}
		if out[i].svc.Name != out[j].svc.Name {
			return out[i].svc.Name < out[j].svc.Name
		}
		return out[i].svc.Workload < out[j].svc.Workload
	})
	return out
}

// serviceOf describes the service a pod belongs to. Its Workload is the
// pod's identity (see identity), by which its pods are found again.
func serviceOf(pod v1.Pod) types.Service {
	name, kind, backing := identity(pod)
	svc := types.Service{Name: name, SanitizedName: name, Kind: kind, Backing: backing}
	svc.Workload = qualify(svc)
	return svc
}

// identity is the service a pod belongs to: a backing service by its
// infraComponentLabel, else the workload that owns it. It doesn't depend on
// labels a workload's replicas may not all carry yet (during an upgrade), so
// every replica of one workload gets the same identity.
func identity(pod v1.Pod) (name, kind string, backing bool) {
	name, kind = ownerOf(pod)
	if v := pod.Labels[infraComponentLabel]; v != "" {
		return v, kind, true
	}
	return name, kind, false
}

// qualify is svc's kind-qualified name: deployment/web, statefulset/db,
// backing/aws-emulator. It names svc unambiguously.
func qualify(svc types.Service) string {
	if svc.Backing {
		return BackingKind + "/" + svc.Name
	}
	return strings.ToLower(svc.Kind) + "/" + svc.Name
}

// identityKey is qualify for the service pod belongs to.
func identityKey(pod v1.Pod) string {
	svc := serviceOf(pod)
	return svc.Workload
}

// ownerOf names the workload that owns pod and its kind. A ReplicaSet made by
// a Deployment is named for the Deployment; a pod with no owner is its own.
func ownerOf(pod v1.Pod) (name, kind string) {
	for _, ref := range pod.OwnerReferences {
		if ref.Controller == nil || !*ref.Controller {
			continue
		}
		if ref.Kind == "ReplicaSet" {
			if hash := pod.Labels[podTemplateHashLabel]; generatedHash(hash) && strings.HasSuffix(ref.Name, "-"+hash) {
				return strings.TrimSuffix(ref.Name, "-"+hash), "Deployment"
			}
		}
		return ref.Name, ref.Kind
	}
	return pod.Name, "Pod"
}

// generatedHash reports whether hash looks like the pod-template-hash a
// Deployment gives its ReplicaSets: Kubernetes writes it in the safe-encoding
// alphabet (no vowels, no 0, 1 or 3), so a hand-made ReplicaSet such as
// api-blue (hash "blue") is not taken for Deployment api's.
func generatedHash(hash string) bool {
	return hash != "" && len(hash) <= 10 &&
		strings.Trim(hash, "bcdfghjklmnpqrstvwxz2456789") == ""
}

// containerPorts lists the ports pod's containers declare.
func containerPorts(pod v1.Pod) []string {
	var ports []string
	seen := map[int32]bool{}
	for _, c := range pod.Spec.Containers {
		for _, p := range c.Ports {
			if !seen[p.ContainerPort] {
				seen[p.ContainerPort] = true
				ports = append(ports, strconv.Itoa(int(p.ContainerPort)))
			}
		}
	}
	return ports
}

// sortPods puts the pod best to connect to first: a ready running pod, then a
// running one, then a pending one, then the rest (a finished Job's pod still
// has logs). Pods being deleted go after the others of their rank.
func sortPods(pods []v1.Pod) {
	sort.SliceStable(pods, func(i, j int) bool {
		ri, rj := podRank(pods[i]), podRank(pods[j])
		if ri != rj {
			return ri < rj
		}
		return pods[i].DeletionTimestamp == nil && pods[j].DeletionTimestamp != nil
	})
}

func podRank(pod v1.Pod) int {
	switch pod.Status.Phase {
	case v1.PodRunning:
		if podReady(pod) {
			return 0
		}
		return 1
	case v1.PodPending:
		return 2
	default:
		return 3
	}
}

func podReady(pod v1.Pod) bool {
	for _, c := range pod.Status.Conditions {
		if c.Type == v1.PodReady {
			return c.Status == v1.ConditionTrue
		}
	}
	return false
}

// selectPods keeps the pods whose identity is svc's.
func selectPods(pods []v1.Pod, svc *types.Service) []v1.Pod {
	var out []v1.Pod
	for _, pod := range pods {
		if identityKey(pod) == svc.Workload {
			out = append(out, pod)
		}
	}
	return out
}

// matchService finds name among ws.
//
// A qualified name (deployment/web, backing/aws-emulator) matches only that
// service. A bare name matches the service of that name, else the one
// workload whose name ends in "-name" (a chart's release prefix), else the
// one whose pods carry name as their app.kubernetes.io/component or name
// label. A bare name that fits more than one service (a Deployment and a
// StatefulSet both called cache, or a workload named like a backing service)
// is ambiguous: the error lists the qualified names to pass instead.
func matchService(ws []workload, name string) (*types.Service, error) {
	if kind, bare, ok := strings.Cut(name, "/"); ok {
		for i := range ws {
			if strings.EqualFold(ws[i].svc.Workload, strings.ToLower(kind)+"/"+bare) {
				return &ws[i].svc, nil
			}
		}
		return nil, nil
	}

	var exact, suffixed, labeled []*types.Service
	for i := range ws {
		switch {
		case ws[i].svc.Name == name:
			exact = append(exact, &ws[i].svc)
		case !ws[i].svc.Backing && strings.HasSuffix(ws[i].svc.Name, "-"+name):
			suffixed = append(suffixed, &ws[i].svc)
		}
		if ws[i].aliases[name] {
			labeled = append(labeled, &ws[i].svc)
		}
	}
	for _, found := range [][]*types.Service{exact, suffixed, labeled} {
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil
		default:
			return nil, fmt.Errorf("service %q is ambiguous: it could be %s; pass one of those names", name, qualifiedNames(found))
		}
	}
	return nil, nil
}

func qualifiedNames(svcs []*types.Service) string {
	names := make([]string, len(svcs))
	for i, s := range svcs {
		names[i] = s.Workload
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// resolve finds name, which core doesn't list, among the workloads ws found in
// the namespace. A Compose app's other pods are its services, which core
// lists, so there only the backing services are candidates.
func resolve(attrs types.EnvironmentAttributes, ws []workload, name string) (*types.Service, error) {
	if !isHelm(attrs) {
		var backing []workload
		for _, w := range ws {
			if w.svc.Backing {
				backing = append(backing, w)
			}
		}
		ws = backing
	}
	svc, err := matchService(ws, name)
	if err != nil {
		return nil, err
	}
	if svc == nil {
		return nil, notFound(name, services(attrs, ws))
	}
	return svc, nil
}

// notFound says name isn't a service, and which services there are.
func notFound(name string, svcs []types.Service) error {
	if len(svcs) == 0 {
		return fmt.Errorf("service %q is not found: the environment has no running services, check that it's running", name)
	}
	names := make([]string, len(svcs))
	for i := range svcs {
		names[i] = svcs[i].Name
	}
	return fmt.Errorf("service %q is not found; the environment's services are: %s", name, strings.Join(names, ", "))
}

// isHelm reports whether attrs are a Helm chart app's, whose services core
// doesn't list. An older Shipyard sends no source type: an empty list there
// means the same.
func isHelm(attrs types.EnvironmentAttributes) bool {
	return attrs.SourceType == types.SourceHelm || (attrs.SourceType == "" && len(attrs.Services) == 0)
}

// services is what get services shows: for a Helm chart app, the workloads
// found in the namespace; for a Compose app, core's list. Backing services are
// added to both.
func services(attrs types.EnvironmentAttributes, ws []workload) []types.Service {
	helm := isHelm(attrs)
	var out []types.Service
	if !helm {
		out = append(out, attrs.Services...)
	}
	for _, w := range ws {
		if helm || w.svc.Backing {
			out = append(out, w.svc)
		}
	}
	// A bare name two services share is ambiguous: show those by their
	// qualified names, which exec, logs and port-forward take.
	count := map[string]int{}
	for _, svc := range out {
		count[svc.Name]++
	}
	for i := range out {
		if count[out[i].Name] > 1 && out[i].Workload != "" {
			out[i].Name = out[i].Workload
		}
	}
	return out
}

// PortForwardHint says how to reach a backing service through a port-forward
// to localPort, or returns "" for any other service. It never holds a secret:
// a database's admin password stays in its pod, and the emulator's keys are
// the fixed dummy ones it accepts.
func PortForwardHint(envID string, svc *types.Service, localPort string) string {
	if svc == nil || !svc.Backing {
		return ""
	}
	return BackingHint(envID, BackingKind+"/"+svc.Name, localPort)
}

// BackingHint is PortForwardHint for a service known only by the name the user
// gave: a backing service's bare name, or one qualified by backing/. A name
// with any other qualifier (statefulset/preview-postgres) is an app's own
// workload and gets no hint. localPort is used only if it is a valid port
// number; envID is shell-quoted.
func BackingHint(envID, name, localPort string) string {
	if kind, bare, ok := strings.Cut(name, "/"); ok {
		if kind != BackingKind {
			return ""
		}
		name = bare
	}
	if _, err := parsePort(localPort); err != nil {
		localPort = "<local port>"
	}
	env := shellQuote(envID)
	switch name {
	case AWSEmulatorService:
		return fmt.Sprintf("The AWS emulator is at http://localhost:%s. Use the dummy credentials it accepts:\n\n"+
			"  export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_DEFAULT_REGION=us-east-1\n"+
			"  aws --endpoint-url http://localhost:%s s3 ls\n\n"+
			"The region is us-east-1 unless the app's backingServices.aws.region sets another.", localPort, localPort)
	case PreviewPostgresService:
		return fmt.Sprintf("The preview Postgres database is at localhost:%s, admin user postgres:\n\n"+
			"  psql -h localhost -p %s -U postgres\n\n"+
			"Its password is in the database's pod; print it with:\n\n"+
			"  shipyard exec --env %s --service backing/%s -- cat /shipyard-db/postgres/.shipyard-admin-password",
			localPort, localPort, env, name)
	case PreviewMySQLService:
		return fmt.Sprintf("The preview MySQL database is at 127.0.0.1:%s, admin user root:\n\n"+
			"  mysql -h 127.0.0.1 -P %s -u root -p\n\n"+
			"Its password is in the database's pod; print it with:\n\n"+
			"  shipyard exec --env %s --service backing/%s -- cat /shipyard-db/mysql/.shipyard-admin-password",
			localPort, localPort, env, name)
	}
	return ""
}

// LocalPort is the local side of a port-forward spec such as "8080:80" or "80".
func LocalPort(spec string) string {
	local, _, _ := strings.Cut(spec, ":")
	return local
}

// ValidatePorts checks port-forward specs: each "[local:]remote", both ports
// numbers from 1 to 65535. Anything else is refused before it reaches a
// command line or a hint.
func ValidatePorts(specs []string) error {
	if len(specs) == 0 {
		return fmt.Errorf("no ports given: pass [local:]remote, for example 8080:80")
	}
	for _, spec := range specs {
		local, remote, hasLocal := strings.Cut(spec, ":")
		if !hasLocal {
			remote = local
		}
		if _, err := parsePort(remote); err != nil {
			return fmt.Errorf("invalid port %q: pass [local:]remote, each a number from 1 to 65535, for example 8080:80", spec)
		}
		// An empty or 0 local port lets client-go pick a free one.
		if hasLocal && local != "" && local != "0" {
			if _, err := parsePort(local); err != nil {
				return fmt.Errorf("invalid port %q: pass [local:]remote, each a number from 1 to 65535, for example 8080:80", spec)
			}
		}
	}
	return nil
}

// parsePort accepts only 1 to 5 digits naming a port from 1 to 65535.
func parsePort(s string) (int, error) {
	if len(s) == 0 || len(s) > 5 || strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) != -1 {
		return 0, fmt.Errorf("not a port number: %q", s)
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("port out of range: %q", s)
	}
	return n, nil
}

// shellQuote leaves plain words alone and single-quotes anything else, so a
// shell passes it through as one literal argument.
func shellQuote(s string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			strings.ContainsRune("_-./:@%+,", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !plain(r) }) == -1 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
