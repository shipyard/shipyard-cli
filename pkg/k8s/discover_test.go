package k8s

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/shipyard/shipyard-cli/pkg/requests"
	"github.com/shipyard/shipyard-cli/pkg/types"
)

const testNS = "app-ns"

// shipyardComponent is the label Shipyard's Helm post-renderer puts on chart
// pods. Discovery doesn't rely on it: only some replicas carry it mid-upgrade.
const shipyardComponent = "shipyard.build/component"

type podOpt func(*v1.Pod)

func newPod(name string, opts ...podOpt) *v1.Pod {
	p := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNS, Labels: map[string]string{}},
		Spec:       v1.PodSpec{Containers: []v1.Container{{Name: "main"}}},
		Status: v1.PodStatus{
			Phase:      v1.PodRunning,
			Conditions: []v1.PodCondition{{Type: v1.PodReady, Status: v1.ConditionTrue}},
		},
	}
	for _, o := range opts {
		o(p)
	}
	return p
}

func label(k, v string) podOpt { return func(p *v1.Pod) { p.Labels[k] = v } }

func owner(kind, name string) podOpt {
	return func(p *v1.Pod) {
		yes := true
		p.OwnerReferences = append(p.OwnerReferences, metav1.OwnerReference{Kind: kind, Name: name, Controller: &yes})
	}
}

// deployment makes a pod the way a Deployment's ReplicaSet names and labels it.
func deployment(name, hash string) podOpt {
	return func(p *v1.Pod) {
		label(podTemplateHashLabel, hash)(p)
		owner("ReplicaSet", name+"-"+hash)(p)
	}
}

func ports(ps ...int32) podOpt {
	return func(p *v1.Pod) {
		for _, port := range ps {
			p.Spec.Containers[0].Ports = append(p.Spec.Containers[0].Ports, v1.ContainerPort{ContainerPort: port})
		}
	}
}

func phase(ph v1.PodPhase, ready bool) podOpt {
	return func(p *v1.Pod) {
		p.Status.Phase = ph
		status := v1.ConditionFalse
		if ready {
			status = v1.ConditionTrue
		}
		p.Status.Conditions = []v1.PodCondition{{Type: v1.PodReady, Status: status}}
	}
}

func fakeService(pods ...*v1.Pod) *Service {
	cs := fake.NewClientset()
	for _, p := range pods {
		if _, err := cs.CoreV1().Pods(testNS).Create(context.Background(), p, metav1.CreateOptions{}); err != nil {
			panic(err)
		}
	}
	return &Service{clientSet: cs, namespace: testNS}
}

// A Helm chart environment: a release's Deployment and StatefulSet labeled by
// Shipyard, an unlabeled Deployment from an older cluster, the backing
// services and a Terraform runner pod.
func helmEnv() *Service {
	return fakeService(
		newPod("myrel-web-5d4f-abcde", deployment("myrel-web", "5d4fb"), label(shipyardComponent, "myrel-web"),
			label(appComponentLabel, "frontend"), ports(8080)),
		newPod("myrel-web-5d4f-old", deployment("myrel-web", "5d4fb"), label(shipyardComponent, "myrel-web"),
			phase(v1.PodRunning, false), ports(8080)),
		newPod("myrel-postgresql-0", owner("StatefulSet", "myrel-postgresql"), label(shipyardComponent, "myrel-postgresql"),
			label(appNameLabel, "postgresql"), ports(5432)),
		newPod("myrel-worker-7c9b-xyz12", deployment("myrel-worker", "7c9b4"), ports(9000)),
		newPod("aws-emulator-6f-aaaaa", deployment(AWSEmulatorService, "6fd47"), label(infraComponentLabel, AWSEmulatorService),
			ports(4566)),
		newPod("preview-postgres-8a-bbbbb", deployment(PreviewPostgresService, "8bc5f"),
			label(infraComponentLabel, PreviewPostgresService), ports(5432)),
		newPod("terraform-runner-abc", owner("Job", "terraform-runner-1"), label(infraComponentLabel, terraformRunner),
			phase(v1.PodSucceeded, false)),
	)
}

var helmAttrs = types.EnvironmentAttributes{SourceType: types.SourceHelm}

func TestDiscoverHelmEnvironment(t *testing.T) {
	s := helmEnv()
	ws, err := s.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	got := services(helmAttrs, ws)
	type row struct {
		name, kind string
		backing    bool
		ports      string
	}
	var rows []row
	for _, svc := range got {
		rows = append(rows, row{svc.Name, svc.Kind, svc.Backing, strings.Join(svc.Ports, ",")})
	}
	want := []row{
		{"myrel-postgresql", "StatefulSet", false, "5432"},
		{"myrel-web", "Deployment", false, "8080"},
		{"myrel-worker", "Deployment", false, "9000"},
		{AWSEmulatorService, "Deployment", true, "4566"},
		{PreviewPostgresService, "Deployment", true, "5432"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("services:\n got %+v\nwant %+v", rows, want)
	}
}

func TestFindAndConnectHelmEnvironment(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		wantSvc  string
		wantPod  string
		wantKind string
	}{
		{name: "exact workload", query: "myrel-web", wantSvc: "myrel-web", wantPod: "myrel-web-5d4f-abcde"},
		{name: "release prefix dropped", query: "web", wantSvc: "myrel-web", wantPod: "myrel-web-5d4f-abcde"},
		{name: "statefulset", query: "myrel-postgresql", wantSvc: "myrel-postgresql", wantPod: "myrel-postgresql-0"},
		{name: "unlabeled deployment by owner", query: "worker", wantSvc: "myrel-worker", wantPod: "myrel-worker-7c9b-xyz12"},
		{name: "app.kubernetes.io/component label", query: "frontend", wantSvc: "myrel-web", wantPod: "myrel-web-5d4f-abcde"},
		{name: "backing service", query: AWSEmulatorService, wantSvc: AWSEmulatorService, wantPod: "aws-emulator-6f-aaaaa"},
		{name: "preview database", query: PreviewPostgresService, wantSvc: PreviewPostgresService, wantPod: "preview-postgres-8a-bbbbb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := helmEnv()
			svc, err := s.find(context.Background(), helmAttrs, tt.query)
			if err != nil {
				t.Fatal(err)
			}
			if svc.Name != tt.wantSvc {
				t.Fatalf("service = %q, want %q", svc.Name, tt.wantSvc)
			}
			if err := s.use(context.Background(), svc); err != nil {
				t.Fatal(err)
			}
			if s.pod != tt.wantPod || s.container != "main" {
				t.Errorf("pod/container = %s/%s, want %s/main", s.pod, s.container, tt.wantPod)
			}
		})
	}
}

func TestFindHelmEnvironmentErrors(t *testing.T) {
	s := fakeService(
		newPod("a-api-1", owner("StatefulSet", "a-api"), label(shipyardComponent, "a-api")),
		newPod("b-api-1", owner("StatefulSet", "b-api"), label(shipyardComponent, "b-api")),
		newPod("aws-emulator-1", label(infraComponentLabel, AWSEmulatorService)),
	)

	_, err := s.find(context.Background(), helmAttrs, "api")
	if err == nil || !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), "statefulset/a-api, statefulset/b-api") {
		t.Errorf("ambiguous: got %v", err)
	}

	_, err = s.find(context.Background(), helmAttrs, "nope")
	if err == nil || !strings.Contains(err.Error(), "not found") ||
		!strings.Contains(err.Error(), "a-api, b-api, aws-emulator") {
		t.Errorf("not found: got %v", err)
	}

	// The runner is never a service.
	s = fakeService(newPod("terraform-runner-x", label(infraComponentLabel, terraformRunner)))
	if _, err = s.find(context.Background(), helmAttrs, terraformRunner); err == nil {
		t.Error("found the Terraform runner")
	}
}

// A Compose environment keeps core's list, adds the backing services, and
// never offers its other pods by owner name.
func TestComposeEnvironmentWithBackingServices(t *testing.T) {
	attrs := types.EnvironmentAttributes{
		SourceType: "COMPOSE",
		Services:   []types.Service{{Name: "web", SanitizedName: "web", Ports: []string{"80"}}},
	}
	s := fakeService(
		newPod("web-1", deployment("web", "7c9b4"), label("component", "web"), label(shipyardComponent, "web")),
		newPod("mysql-1", deployment(PreviewMySQLService, "2b"), label(infraComponentLabel, PreviewMySQLService), ports(3306)),
	)
	ws, err := s.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, svc := range services(attrs, ws) {
		names = append(names, fmt.Sprintf("%s:%v", svc.Name, svc.Backing))
	}
	if want := []string{"web:false", PreviewMySQLService + ":true"}; !reflect.DeepEqual(names, want) {
		t.Errorf("services = %v, want %v", names, want)
	}

	svc, err := s.find(context.Background(), attrs, "web")
	if err != nil || svc.Workload != "" {
		t.Fatalf("web: %+v, %v", svc, err)
	}
	if err := s.use(context.Background(), svc); err != nil || s.pod != "web-1" {
		t.Errorf("web pod = %q, %v", s.pod, err)
	}

	svc, err = s.find(context.Background(), attrs, PreviewMySQLService)
	if err != nil || !svc.Backing {
		t.Fatalf("mysql: %+v, %v", svc, err)
	}
	if err := s.use(context.Background(), svc); err != nil || s.pod != "mysql-1" {
		t.Errorf("mysql pod = %q, %v", s.pod, err)
	}

	// Release-prefix matching is only for Helm workloads.
	if _, err = s.find(context.Background(), attrs, "eb"); err == nil {
		t.Error("expected not found")
	}
}

func TestSortPodsPrefersReadyRunning(t *testing.T) {
	pods := []v1.Pod{
		*newPod("done", phase(v1.PodSucceeded, false)),
		*newPod("pending", phase(v1.PodPending, false)),
		*newPod("starting", phase(v1.PodRunning, false)),
		*newPod("ready"),
	}
	sortPods(pods)
	var got []string
	for _, p := range pods {
		got = append(got, p.Name)
	}
	if want := []string{"ready", "starting", "pending", "done"}; !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestKubeconfigError(t *testing.T) {
	disabled := requests.NewAPIError(http.StatusBadRequest,
		[]byte(`{"errors":[{"title":"Port forwarding not enabled for this environment","status":400}]}`))
	if err := kubeconfigError(disabled); !errors.Is(err, ErrPortForwardingDisabled) {
		t.Errorf("disabled: got %v", err)
	}
	missing := requests.NewAPIError(http.StatusNotFound,
		[]byte(`{"errors":[{"title":"Application kubeconfig not found!","status":404}]}`))
	if err := kubeconfigError(missing); !errors.Is(err, ErrPortForwardingDisabled) ||
		!strings.Contains(err.Error(), "may not be running") {
		t.Errorf("missing: got %v", err)
	}
	other := errors.New("timeout")
	if err := kubeconfigError(other); err != other {
		t.Errorf("other: got %v", err)
	}
}

func TestPortForwardHint(t *testing.T) {
	emulator := &types.Service{Name: AWSEmulatorService, Backing: true}
	hint := PortForwardHint("env-1", emulator, LocalPort("4567:4566"))
	for _, want := range []string{"http://localhost:4567", "AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test", "us-east-1"} {
		if !strings.Contains(hint, want) {
			t.Errorf("emulator hint lacks %q: %s", want, hint)
		}
	}
	db := &types.Service{Name: PreviewMySQLService, Backing: true}
	if hint := PortForwardHint("env-1", db, LocalPort("3306")); !strings.Contains(hint, "-P 3306 -u root") {
		t.Errorf("mysql hint: %s", hint)
	}
	if hint := PortForwardHint("env-1", &types.Service{Name: "web"}, "80"); hint != "" {
		t.Errorf("web got a hint: %s", hint)
	}
}

// A Deployment and a StatefulSet of one name are two services: the bare name
// is ambiguous, each qualified name finds its own pods, and get services
// shows them qualified.
func TestSameNameDifferentKinds(t *testing.T) {
	s := fakeService(
		newPod("cache-6c-aaaaa", deployment("cache", "6c8d5"), ports(6379)),
		newPod("cache-0", owner("StatefulSet", "cache"), ports(6380)),
		newPod("web-1", owner("StatefulSet", "web")),
	)
	ws, err := s.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, svc := range services(helmAttrs, ws) {
		names = append(names, svc.Name)
	}
	if want := []string{"deployment/cache", "statefulset/cache", "web"}; !reflect.DeepEqual(names, want) {
		t.Errorf("services = %v, want %v", names, want)
	}

	_, err = s.find(context.Background(), helmAttrs, "cache")
	if err == nil || !strings.Contains(err.Error(), "ambiguous") ||
		!strings.Contains(err.Error(), "deployment/cache, statefulset/cache") {
		t.Errorf("bare name: got %v", err)
	}

	for query, wantPod := range map[string]string{
		"deployment/cache":  "cache-6c-aaaaa",
		"statefulset/cache": "cache-0",
		"StatefulSet/cache": "cache-0",
		"statefulset/web":   "web-1",
	} {
		svc, err := s.find(context.Background(), helmAttrs, query)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if err := s.use(context.Background(), svc); err != nil || s.pod != wantPod {
			t.Errorf("%s: pod = %q, %v; want %s", query, s.pod, err, wantPod)
		}
	}

	if _, err := s.find(context.Background(), helmAttrs, "job/cache"); err == nil {
		t.Error("job/cache: expected not found")
	}
}

// An app workload named like a backing service doesn't hide it: the bare name
// is ambiguous, and both qualified names work.
func TestWorkloadNamedLikeBackingService(t *testing.T) {
	s := fakeService(
		newPod("preview-postgres-0", owner("StatefulSet", PreviewPostgresService)),
		newPod("preview-postgres-8a-bbbbb", deployment(PreviewPostgresService, "8bc5f"),
			label(infraComponentLabel, PreviewPostgresService)),
	)
	_, err := s.find(context.Background(), helmAttrs, PreviewPostgresService)
	if err == nil || !strings.Contains(err.Error(), "backing/preview-postgres, statefulset/preview-postgres") {
		t.Errorf("bare name: got %v", err)
	}

	for query, wantPod := range map[string]string{
		"backing/" + PreviewPostgresService:     "preview-postgres-8a-bbbbb",
		"statefulset/" + PreviewPostgresService: "preview-postgres-0",
	} {
		svc, err := s.find(context.Background(), helmAttrs, query)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if err := s.use(context.Background(), svc); err != nil || s.pod != wantPod {
			t.Errorf("%s: pod = %q, %v; want %s", query, s.pod, err, wantPod)
		}
	}
}

// Mid-upgrade only the new replica carries Shipyard's label, and it is
// crash-looping: the healthy unlabeled replica of the same Deployment wins.
func TestMixedLabelsDuringUpgradePreferHealthyReplica(t *testing.T) {
	s := fakeService(
		newPod("api-new1-crash", deployment("api", "bd7f9"), label(shipyardComponent, "api"), phase(v1.PodRunning, false)),
		newPod("api-old1-ok", deployment("api", "5f6d8"), ports(8080)),
	)
	ws, err := s.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := services(helmAttrs, ws); len(got) != 1 || got[0].Name != "api" {
		t.Fatalf("services = %+v, want one api", got)
	}

	svc, err := s.find(context.Background(), helmAttrs, "api")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.use(context.Background(), svc); err != nil {
		t.Fatal(err)
	}
	if s.pod != "api-old1-ok" {
		t.Errorf("pod = %q, want the ready replica api-old1-ok", s.pod)
	}
	if len(s.pods) != 2 {
		t.Errorf("pods = %d, want both replicas", len(s.pods))
	}
}

func TestValidatePorts(t *testing.T) {
	for _, ok := range [][]string{{"80"}, {"8080:80"}, {"1:65535", "5432"}, {":5432"}, {"0:5432"}} {
		if err := ValidatePorts(ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range [][]string{
		nil, {""}, {"5433$(touch /tmp/pwn):5432"}, {"0"}, {"65536"}, {"123456"}, {"80:"}, {":0"},
		{"1:2:3"}, {"-1"}, {"+80"}, {" 80"}, {"80", "x"},
	} {
		if err := ValidatePorts(bad); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

// A hint only ever holds a validated port, and quotes the environment ID.
func TestBackingHintQuotingAndQualifiers(t *testing.T) {
	hint := BackingHint("env 1;x", "backing/"+PreviewPostgresService, "5433$(id)")
	if strings.Contains(hint, "$(id)") || !strings.Contains(hint, "-p <local port>") {
		t.Errorf("unvalidated port reached the hint: %s", hint)
	}
	if !strings.Contains(hint, "--env 'env 1;x' --service backing/preview-postgres") {
		t.Errorf("environment not quoted: %s", hint)
	}
	if hint := BackingHint("env-1", "statefulset/"+PreviewPostgresService, "5433"); hint != "" {
		t.Errorf("an app workload got a hint: %s", hint)
	}
	if hint := BackingHint("env-1", "backing/"+AWSEmulatorService, "4566"); !strings.Contains(hint, "http://localhost:4566") {
		t.Errorf("emulator hint: %s", hint)
	}
}

// A Helm environment never takes a service from core's list, whose entries
// lead to the Compose component label its pods don't carry.
func TestHelmEnvironmentIgnoresCoreList(t *testing.T) {
	attrs := types.EnvironmentAttributes{
		SourceType: types.SourceHelm,
		Services:   []types.Service{{Name: "web", SanitizedName: "web"}},
	}
	s := fakeService(newPod("rel-web-1a-aaaaa", deployment("rel-web", "7c9b4")))
	svc, err := s.find(context.Background(), attrs, "web")
	if err != nil {
		t.Fatal(err)
	}
	if svc.Workload != "deployment/rel-web" {
		t.Errorf("service = %+v, want the discovered deployment/rel-web", svc)
	}
	if err := s.use(context.Background(), svc); err != nil || s.pod != "rel-web-1a-aaaaa" {
		t.Errorf("pod = %q, %v", s.pod, err)
	}
}

// A hand-made ReplicaSet whose name happens to end in its pods'
// pod-template-hash isn't taken for a Deployment's: Kubernetes writes that
// hash without vowels, so "blue" can't be one.
func TestStandaloneReplicaSetIsNotADeployment(t *testing.T) {
	s := fakeService(
		newPod("api-6d9f8-aaaaa", deployment("api", "6d9f8"), ports(8080)),
		newPod("api-blue-bbbbb", owner("ReplicaSet", "api-blue"), label(podTemplateHashLabel, "blue"), ports(8080)),
	)
	ws, err := s.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, svc := range services(helmAttrs, ws) {
		got = append(got, svc.Kind+"/"+svc.Name)
	}
	sort.Strings(got)
	if want := []string{"Deployment/api", "ReplicaSet/api-blue"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDiscoverLeavesOutShipyardsOwnPods(t *testing.T) {
	s := fakeService(
		newPod("web-1", deployment("web", "5d4fb")),
		newPod("traffic-manager-0", owner("StatefulSet", "traffic-manager"), label("telepresence", "manager"),
			label(noExecLabel, "true")),
		newPod("overlay-proxy-1", deployment("overlay-proxy", "7c9b4"), label("shipyard.build/overlay-proxy", "true")),
		newPod("shipyard-overlay-traffic-1", deployment("shipyard-overlay-traffic", "8bc5f"),
			label("shipyard.build/overlay-traffic", "true")),
		// the customer's own chart installs Telepresence
		newPod("their-manager-1", deployment("their-manager", "6fd47"), label("telepresence", "manager")),
		// a customer's pod that only forbids a shell
		newPod("vault-1", deployment("vault", "9d8c7"), label(noExecLabel, "true")),
	)
	ws, err := s.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range ws {
		got = append(got, w.svc.Name)
	}
	if want := []string{"their-manager", "vault", "web"}; !reflect.DeepEqual(got, want) {
		t.Errorf("services = %v, want %v", got, want)
	}
}
