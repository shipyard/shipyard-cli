package k8s

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/docker/cli/cli/streams"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"

	"github.com/shipyard/shipyard-cli/pkg/client"
	"github.com/shipyard/shipyard-cli/pkg/display"
	"github.com/shipyard/shipyard-cli/pkg/requests"
	"github.com/shipyard/shipyard-cli/pkg/types"
)

type Service struct {
	restConfig *rest.Config
	clientSet  kubernetes.Interface
	client     client.Client
	namespace  string
	pod        string
	// container is the pod's default container, named on every log and exec
	// call: without it the API refuses a pod that has a sidecar
	container string
	// pods are the service's pods, listed when the Service was created
	pods []v1.Pod
}

// New connects to the pod of svc, a service of environment id.
func New(c client.Client, id string, svc *types.Service) (_ *Service, err error) {
	defer func() { err = explainAccessError(err) }()
	s, err := connect(c, id)
	if err != nil {
		return nil, err
	}
	if err := s.use(context.TODO(), svc); err != nil {
		return nil, err
	}
	return s, nil
}

// Open finds the service named serviceName in environment id and connects to
// its pod. A service core lists (a Compose service) is used as it is. Any
// other name is looked up among the namespace's pods: a Helm chart's
// workloads, and the backing services (AWS emulator, preview databases) of
// either kind of app. It returns the service it found, too.
func Open(c client.Client, id, serviceName string) (*Service, *types.Service, error) {
	if serviceName == "" {
		return nil, nil, fmt.Errorf("service name not provided")
	}
	attrs, err := envAttributes(c, id)
	if err != nil {
		return nil, nil, err
	}
	s, err := connect(c, id)
	if err != nil {
		return nil, nil, err
	}
	svc, err := s.find(context.TODO(), attrs, serviceName)
	if err != nil {
		return nil, nil, err
	}
	if err := s.use(context.TODO(), svc); err != nil {
		return nil, nil, err
	}
	return s, svc, nil
}

// FindService resolves serviceName in environment id the way Open does,
// without connecting to a pod.
func FindService(c client.Client, id, serviceName string) (*types.Service, error) {
	if serviceName == "" {
		return nil, fmt.Errorf("service name not provided")
	}
	attrs, err := envAttributes(c, id)
	if err != nil {
		return nil, err
	}
	s, err := connect(c, id)
	if err != nil {
		return nil, err
	}
	return s.find(context.TODO(), attrs, serviceName)
}

// ListServices lists environment id's services: core's list for a Compose
// app, the workloads in its namespace for a Helm chart app, and for both the
// backing services. A Compose app whose kubeconfig can't be had (port
// forwarding off, or not running) gets core's list alone, as before.
func ListServices(c client.Client, id string) ([]types.Service, error) {
	attrs, err := envAttributes(c, id)
	if err != nil {
		return nil, err
	}
	var svcs []types.Service
	s, err := connect(c, id)
	if err == nil {
		var ws []workload
		if ws, err = s.discover(context.TODO()); err == nil {
			svcs = services(attrs, ws)
		}
	}
	if err != nil {
		if isHelm(attrs) {
			return nil, err
		}
		log.Printf("Listing core's services only, without backing services: %v", err)
		svcs = attrs.Services
	}
	if len(svcs) == 0 {
		return nil, fmt.Errorf("no services found for environment, check if it's running")
	}
	return svcs, nil
}

func envAttributes(c client.Client, id string) (types.EnvironmentAttributes, error) {
	if id == "" {
		return types.EnvironmentAttributes{}, fmt.Errorf("environment ID not provided")
	}
	env, err := c.EnvByID(id)
	if err != nil {
		return types.EnvironmentAttributes{}, err
	}
	return env.Data.Attributes, nil
}

// ConnectError is a failure to reach the environment's cluster (its
// kubeconfig, or the client made from it), as opposed to a service that
// isn't there.
type ConnectError struct{ Err error }

func (e *ConnectError) Error() string { return e.Err.Error() }
func (e *ConnectError) Unwrap() error { return e.Err }

// connect is newService, its errors a *ConnectError.
func connect(c client.Client, id string) (*Service, error) {
	s, err := newService(c, id)
	if err != nil {
		return nil, &ConnectError{Err: err}
	}
	return s, nil
}

// newService fetches environment id's kubeconfig and makes a client for its namespace.
func newService(c client.Client, id string) (*Service, error) {
	s := Service{client: c}
	// Kept in memory: logs, exec and port-forward don't need a file, and
	// ~/.shipyard/kubeconfig belongs to telepresence, whose session for another
	// environment may be using it. The MCP get_logs tool is labeled read-only.
	body, err := fetchKubeconfig(c, id)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve kubeconfig: %w", kubeconfigError(err))
	}
	cfg, err := clientcmd.NewClientConfigFromBytes(body)
	if err != nil {
		return nil, fmt.Errorf("failed to parse kubeconfig: %w", err)
	}

	rawConfig, err := cfg.RawConfig()
	if err != nil {
		return nil, err
	}

	current, ok := rawConfig.Contexts[rawConfig.CurrentContext]
	if !ok || current == nil {
		return nil, fmt.Errorf("kubeconfig does not have a context set")
	}
	s.namespace = current.Namespace

	restConfig, err := cfg.ClientConfig()
	if err != nil {
		return nil, err
	}
	s.restConfig = restConfig

	clientSet, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, err
	}
	s.clientSet = clientSet
	return &s, nil
}

// ErrPortForwardingDisabled is returned when Shipyard won't give out an
// environment's kubeconfig, which exec, logs and port-forward all need.
var ErrPortForwardingDisabled = errors.New("port forwarding is not enabled for this environment: " +
	"turn it on for the org or the app in Shipyard (a Helm chart environment also needs a Shipyard cluster " +
	"version that allows it), then try again")

// kubeconfigError explains the kubeconfig endpoint's refusals.
func kubeconfigError(err error) error {
	apiErr, ok := requests.AsAPIError(err)
	if !ok {
		return err
	}
	msg := strings.ToLower(apiErr.Error())
	switch {
	case strings.Contains(msg, "port forwarding not enabled"):
		return fmt.Errorf("%w (%v)", ErrPortForwardingDisabled, err)
	case apiErr.StatusCode == http.StatusNotFound && strings.Contains(msg, "kubeconfig"):
		return fmt.Errorf("%v: the environment may not be running; if it is, %w", err, ErrPortForwardingDisabled)
	}
	return err
}

// find resolves name among the environment's services (see Open).
func (c *Service) find(ctx context.Context, attrs types.EnvironmentAttributes, name string) (*types.Service, error) {
	// Core's list names a Compose app's services. A Helm chart app's pods
	// don't carry the component label that list leads to, so it is found by
	// discovery alone.
	if !isHelm(attrs) {
		for i := range attrs.Services {
			if attrs.Services[i].Name == name {
				return &attrs.Services[i], nil
			}
		}
	}
	ws, err := c.discover(ctx)
	if err != nil {
		return nil, err
	}
	return resolve(attrs, ws, name)
}

// discover lists the namespace's pods and groups them into services.
func (c *Service) discover(ctx context.Context) ([]workload, error) {
	pods, err := c.clientSet.CoreV1().Pods(c.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to list the environment's pods: %w", err)
	}
	return discover(pods.Items), nil
}

// use points this Service at svc's best pod and its default container.
func (c *Service) use(ctx context.Context, svc *types.Service) error {
	pod, err := c.podForService(ctx, svc)
	if err != nil {
		return err
	}
	c.pod = pod.Name
	c.container = defaultContainer(pod)
	return nil
}

// Exec runs a command in the service's pod with this process's stdin, stdout
// and stderr. With stdin on a terminal it is an interactive session: a TTY in
// the pod and the local terminal in raw mode. With stdin piped or redirected it
// runs as `kubectl exec -i` does: no TTY, so the command reads the input to its
// end and sees EOF, stdout and stderr stay apart, and a non-zero exit comes
// back as an *ExitError with the command's code.
func (c *Service) Exec(args []string, input *InputActivity) (err error) {
	defer func() { err = explainAccessError(err) }()
	in := streams.NewIn(os.Stdin)
	tty := in.IsTerminal()

	req := c.clientSet.CoreV1().RESTClient().Post().Resource("pods").Name(c.pod).
		Namespace(c.namespace).SubResource("exec")
	req.VersionedParams(execOptions(c.container, args, tty), scheme.ParameterCodec)
	exec, err := newExecutor(c.restConfig, req.URL())
	if err != nil {
		return err
	}

	if tty {
		if err := in.SetRawTerminal(); err != nil {
			return err
		}
		defer in.RestoreTerminal()
	}

	// No deadline: an interactive session lasts as long as the user wants it.
	return execResult(exec.StreamWithContext(context.Background(),
		streamOptions(input.Reader(in), os.Stdout, os.Stderr, tty)), tty)
}

func execOptions(container string, args []string, tty bool) *v1.PodExecOptions {
	return &v1.PodExecOptions{
		Container: container,
		Command:   args,
		Stdin:     true,
		Stdout:    true,
		Stderr:    true,
		TTY:       tty,
	}
}

func streamOptions(stdin io.Reader, stdout, stderr io.Writer, tty bool) remotecommand.StreamOptions {
	opts := remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: stderr}
	if tty {
		opts.TerminalSizeQueue = &fixedTerminalSizeQueue{}
	}
	return opts
}

// ExitError is a piped exec whose command exited non-zero. The CLI exits with
// Code and prints nothing more, so a script sees the command's own status.
type ExitError struct{ Code int }

func (e *ExitError) Error() string {
	return fmt.Sprintf("command terminated with exit code %d", e.Code)
}

// execResult turns a piped exec's non-zero exit into an *ExitError. An
// interactive session's error is returned as it was.
func execResult(err error, tty bool) error {
	var exitErr utilexec.CodeExitError
	if !tty && errors.As(err, &exitErr) {
		return &ExitError{Code: exitErr.Code}
	}
	return err
}

// ExecOutput is what a non-interactive command wrote before it finished.
type ExecOutput struct {
	Stdout    string
	Stderr    string
	ExitCode  int
	Truncated bool
}

// ExecCapture runs a command in the service's pod and returns what it wrote.
//
// This is Exec without the terminal: no stdin is attached and no TTY is
// requested, so it fits a caller that has one request and wants one response,
// such as the MCP server. Dropping the TTY also keeps stdout and stderr on
// separate streams, which a TTY merges.
//
// A command that exits non-zero is not an error here: its output and exit code
// are the answer. An error means the exec never ran or the stream broke.
//
// maxBytes caps each stream; zero or less means no cap. Cap what you hand to a
// model: `cat` on a large file otherwise fills its context with one tool result.
func (c *Service) ExecCapture(ctx context.Context, args []string, maxBytes int) (_ ExecOutput, err error) {
	defer func() { err = explainAccessError(err) }()
	req := c.clientSet.CoreV1().RESTClient().Post().Resource("pods").Name(c.pod).
		Namespace(c.namespace).SubResource("exec")
	option := &v1.PodExecOptions{
		Container: c.container,
		Command:   args,
		Stdin:     false,
		Stdout:    true,
		Stderr:    true,
		TTY:       false,
	}

	req.VersionedParams(option, scheme.ParameterCodec)
	executor, err := newExecutor(c.restConfig, req.URL())
	if err != nil {
		return ExecOutput{}, err
	}

	stdout := &cappedBuffer{limit: maxBytes}
	stderr := &cappedBuffer{limit: maxBytes}

	// StreamWithContext closes the connection when ctx ends, so a timeout frees
	// the stream instead of leaving it copying in the background. It does not
	// kill the process in the pod: with no TTY to hang up, a process that writes
	// again dies on the closed pipe, and one that never writes runs until it
	// exits. The copy can still be mid-write as this returns, which is why the
	// buffers are mutex-guarded.
	streamErr := executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdout: stdout,
		Stderr: stderr,
	})
	// A command that finished as the deadline passed still has a real result.
	if ctxErr := ctx.Err(); streamErr != nil && ctxErr != nil {
		return ExecOutput{
			Stdout:    stdout.String(),
			Stderr:    stderr.String(),
			Truncated: stdout.Truncated() || stderr.Truncated(),
		}, ctxErr
	}

	out := ExecOutput{
		Stdout:    stdout.String(),
		Stderr:    stderr.String(),
		Truncated: stdout.Truncated() || stderr.Truncated(),
	}

	if streamErr != nil {
		// The command ran and exited non-zero: report that as a result, the way
		// a shell does, rather than losing the output to an error return.
		var exitErr utilexec.CodeExitError
		if errors.As(streamErr, &exitErr) {
			out.ExitCode = exitErr.Code
			return out, nil
		}

		return out, streamErr
	}

	return out, nil
}

// cappedBuffer collects up to limit bytes and counts the rest as truncated. It
// is safe for concurrent use: the stream copy writes to it from its own
// goroutine while a timed-out ExecCapture reads what arrived.
type cappedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (w *cappedBuffer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buf.String()
}

func (w *cappedBuffer) Truncated() bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.truncated
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.limit <= 0 {
		return w.buf.Write(p)
	}

	room := w.limit - w.buf.Len()
	if w.truncated || room <= 0 {
		// Report the whole write as accepted: the caller is a stream copy that
		// treats a short write as an error and would abort the exec.
		w.truncated = true
		return len(p), nil
	}

	if len(p) > room {
		w.truncated = true

		// Cut at a character boundary: half a UTF-8 sequence becomes U+FFFD
		// once the output is marshalled to JSON.
		cut := room
		for cut > 0 && !utf8.RuneStart(p[cut]) {
			cut--
		}
		if _, err := w.buf.Write(p[:cut]); err != nil {
			return 0, err
		}
		return len(p), nil
	}

	return w.buf.Write(p)
}

func (c *Service) Logs(follow bool, tail int64) (err error) {
	defer func() { err = explainAccessError(err) }()
	opts := v1.PodLogOptions{
		Container: c.container,
		Follow:    follow,
		TailLines: &tail,
	}
	req := c.clientSet.CoreV1().Pods(c.namespace).GetLogs(c.pod, &opts)

	podLogs, err := req.Stream(context.TODO())
	if err != nil {
		return err
	}
	defer func() { _ = podLogs.Close() }()

	if !follow {
		var buf bytes.Buffer
		if _, err = io.Copy(&buf, podLogs); err != nil {
			return err
		}
		display.Print(buf.String())
		return nil
	}

	for {
		buf := make([]byte, 2000)
		bytesRead, err := podLogs.Read(buf)
		if bytesRead > 0 {
			display.Print(string(buf[:bytesRead]))
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// GetLogsAsString returns logs as a string instead of printing them
// This is used by the MCP logs service to capture log output
func (c *Service) GetLogsAsString(follow bool, tail int64) (_ string, err error) {
	defer func() { err = explainAccessError(err) }()
	return c.logsAsString(v1.PodLogOptions{
		Container: c.container,
		Follow:    follow,
		// Each line's own time, parsed by the MCP logs service
		Timestamps: true,
		TailLines:  &tail,
	})
}

// logsAsString reads the logs of this Service's pod and container into a string.
func (c *Service) logsAsString(opts v1.PodLogOptions) (string, error) {
	podLogs, err := c.clientSet.CoreV1().Pods(c.namespace).GetLogs(c.pod, &opts).Stream(context.TODO())
	if err != nil {
		return "", err
	}
	defer podLogs.Close()

	var buf bytes.Buffer
	if _, err = io.Copy(&buf, podLogs); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func (c *Service) PortForward(ports []string) (err error) {
	defer func() { err = explainAccessError(err) }()
	host := strings.TrimPrefix(c.restConfig.Host, "https://")
	path := fmt.Sprintf("/api/v1/namespaces/%s/pods/%s/portforward", c.namespace, c.pod)
	serverURL := url.URL{Scheme: "https", Host: host, Path: path}

	dialer, err := newPortForwardDialer(c.restConfig, &serverURL)
	if err != nil {
		return err
	}
	stopChan, readyChan := make(chan struct{}, 1), make(chan struct{}, 1)
	out, errOut := new(bytes.Buffer), new(bytes.Buffer)

	forwarder, err := portforward.New(dialer, ports, stopChan, readyChan, out, errOut)
	if err != nil {
		return err
	}

	go func() {
		for range readyChan {
		}

		if s := errOut.String(); s != "" {
			display.Fail(s)
		} else if s = out.String(); s != "" {
			display.Print(s)
		}
	}()

	if err := forwarder.ForwardPorts(); err != nil {
		return err
	}
	return nil
}

// podForService finds svc's pods in the namespace and returns the best one to
// connect to (see sortPods). A Compose service's pods carry its sanitized name
// as their component label. A service found in the namespace gets its pods
// listed again and kept by the identity discovery gave them (svc.Workload),
// so no label only some replicas carry narrows the choice.
func (c *Service) podForService(ctx context.Context, svc *types.Service) (v1.Pod, error) {
	var selector string
	switch {
	case svc.Workload == "":
		selector = "component=" + svc.SanitizedName
	case svc.Backing:
		// A backing service's identity is this label, so it narrows nothing away.
		selector = infraComponentLabel + "=" + svc.Name
	}
	pods, err := c.clientSet.CoreV1().Pods(c.namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return v1.Pod{}, err
	}

	items := pods.Items
	if svc.Workload != "" {
		items = selectPods(items, svc)
	}
	if len(items) == 0 {
		return v1.Pod{}, fmt.Errorf("no pod found for service %s", svc.Name)
	}
	sortPods(items)
	c.pods = items
	return items[0], nil
}

// ContainerState describes a service container's restarts and how it last stopped.
type ContainerState struct {
	Pod       string
	Container string
	// Init is set when Container is an init container
	Init         bool
	Ready        bool
	RestartCount int32
	// Reason and ExitCode describe the last time the container stopped, if it has
	Reason   string
	ExitCode *int32
}

// UseCrashedPod switches this Service (logs, exec and port-forward alike) to the pod and
// container most likely to explain a crash, which may be an init container or a sidecar,
// and returns that container's state. Use a fresh Service for anything else.
func (c *Service) UseCrashedPod() ContainerState {
	pod, ok := pickCrashedPod(c.pods)
	if !ok {
		return ContainerState{Pod: c.pod, Container: c.container}
	}
	state := containerState(pod)
	c.pod = pod.Name
	c.container = state.Container
	return state
}

// pickCrashedPod prefers a pod whose crashed container (see containerState) has restarted,
// since only that one has a previous run to read; then one that isn't ready; then the one
// with the most restarts.
// A pod still starting during a rollout is not ready but has nothing to show yet.
func pickCrashedPod(pods []v1.Pod) (v1.Pod, bool) {
	if len(pods) == 0 {
		return v1.Pod{}, false
	}
	best := pods[0]
	for _, pod := range pods[1:] {
		if crashRank(containerState(pod)).beats(crashRank(containerState(best))) {
			best = pod
		}
	}
	return best, true
}

type rank struct {
	restarted, notReady bool
	restarts            int32
}

func crashRank(s ContainerState) rank {
	return rank{restarted: s.RestartCount > 0, notReady: !s.Ready, restarts: s.RestartCount}
}

func (a rank) beats(b rank) bool {
	if a.restarted != b.restarted {
		return a.restarted
	}
	if a.notReady != b.notReady {
		return a.notReady
	}
	return a.restarts > b.restarts
}

// defaultContainerAnnotation names the container `kubectl logs` and `kubectl exec` use by default.
const defaultContainerAnnotation = "kubectl.kubernetes.io/default-container"

// defaultContainer returns the container `kubectl logs` would read: the annotated one if
// the pod has it, else the first in the spec. Status order doesn't follow spec order.
func defaultContainer(pod v1.Pod) string {
	if name := pod.Annotations[defaultContainerAnnotation]; name != "" {
		for _, container := range pod.Spec.Containers {
			if container.Name == name {
				return name
			}
		}
	}
	if len(pod.Spec.Containers) == 0 {
		return ""
	}
	return pod.Spec.Containers[0].Name
}

// containerState describes the pod's container most likely to explain a crash: the default
// container if it crashed, else an init container or sidecar that did (a failing migration
// leaves the default container waiting, with nothing to show), else the default container.
func containerState(pod v1.Pod) ContainerState {
	name := defaultContainer(pod)
	var main *v1.ContainerStatus
	for i := range pod.Status.ContainerStatuses {
		if pod.Status.ContainerStatuses[i].Name == name {
			main = &pod.Status.ContainerStatuses[i]
			break
		}
	}
	if main == nil || !crashed(*main) {
		for _, status := range pod.Status.InitContainerStatuses {
			if crashed(status) {
				return statusState(pod.Name, status, true)
			}
		}
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name != name && crashed(status) {
				return statusState(pod.Name, status, false)
			}
		}
	}
	if main == nil {
		return ContainerState{Pod: pod.Name, Container: name}
	}
	return statusState(pod.Name, *main, false)
}

// crashed reports whether a container restarted or exited with an error.
func crashed(status v1.ContainerStatus) bool {
	if status.RestartCount > 0 {
		return true
	}
	terminated := lastTerminated(status)
	return terminated != nil && terminated.ExitCode != 0
}

// lastTerminated is how the container last stopped: its previous run if it restarted, else its current one.
func lastTerminated(status v1.ContainerStatus) *v1.ContainerStateTerminated {
	if terminated := status.LastTerminationState.Terminated; terminated != nil {
		return terminated
	}
	return status.State.Terminated
}

func statusState(pod string, status v1.ContainerStatus, init bool) ContainerState {
	state := ContainerState{
		Pod:          pod,
		Container:    status.Name,
		Init:         init,
		Ready:        status.Ready,
		RestartCount: status.RestartCount,
	}
	if terminated := lastTerminated(status); terminated != nil {
		state.Reason = terminated.Reason
		exitCode := terminated.ExitCode
		state.ExitCode = &exitCode
	}
	if waiting := status.State.Waiting; waiting != nil && state.Reason == "" {
		state.Reason = waiting.Reason
	}
	return state
}

// GetPreviousLogsAsString returns the logs of the container's previous run, the one that crashed.
func (c *Service) GetPreviousLogsAsString(tail int64) (_ string, err error) {
	defer func() { err = explainAccessError(err) }()
	return c.logsAsString(v1.PodLogOptions{
		Container: c.container,
		Previous:  true,
		// Each line's own time, parsed by the MCP logs service
		Timestamps: true,
		TailLines:  &tail,
	})
}

// fixedTerminalSizeQueue and its Next method ensure the terminal size remains the same
// after being attached to and detached from a shell in a container.
type fixedTerminalSizeQueue struct{}

func (s *fixedTerminalSizeQueue) Next() *remotecommand.TerminalSize {
	return &remotecommand.TerminalSize{
		Width:  3000,
		Height: 8000,
	}
}
