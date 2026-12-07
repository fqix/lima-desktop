package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/fqix/lima-desktop/internal/lima"
)

// Names of the events pushed to the frontend.
const (
	eventInstancesChanged = "instances:changed"
	eventInstanceProgress = "instance:progress"
)

// Operations in progress on an instance. The values go to the frontend as they are.
const (
	opStarting   = "starting"
	opStopping   = "stopping"
	opRestarting = "restarting"
	opDeleting   = "deleting"
)

const (
	// Interval of the fallback poll next to the event stream; it picks up changes that no event
	// covers.
	pollInterval = 5 * time.Second
	// Events come in bursts during a start; refresh requests within this time are merged.
	refreshDebounce = 300 * time.Millisecond
	listTimeout     = 30 * time.Second
	// A first start downloads the image and runs the provision scripts, so it gets plenty of time:
	// a little more than the timeout of limactl itself.
	startTimeout = lima.StartTimeout + 2*time.Minute
	opTimeout    = 5 * time.Minute

	// How long to wait for the embedded terminals to end when the app quits.
	terminalCloseTimeout = 3 * time.Second

	watchBackoffMin = time.Second
	watchBackoffMax = 30 * time.Second
)

func init() {
	// Register the data types of the events; the binding generator uses them to generate typed
	// event definitions for the frontend.
	application.RegisterEvent[Snapshot](eventInstancesChanged)
	application.RegisterEvent[Progress](eventInstanceProgress)
}

// Snapshot is the complete picture of the instances at one moment.
type Snapshot struct {
	Instances []lima.Instance `json:"instances"`
	// Operations records the instances with an operation in progress: instance name -> operation
	// (starting / stopping / restarting / deleting).
	Operations map[string]string `json:"operations"`
	// Progress holds the latest start progress of the instances with an operation in progress:
	// instance name -> progress. Some steps (installing software, pulling images) sit for minutes
	// without a new event, so it is kept until the operation ends.
	Progress map[string]Progress `json:"progress"`
}

// Progress is one step of progress while an instance starts.
type Progress struct {
	Instance    string `json:"instance"`
	Step        int    `json:"step"`
	Total       int    `json:"total"`
	Description string `json:"description"`
	Done        bool   `json:"done"`
}

// Info describes whether limactl is available.
type Info struct {
	Available bool   `json:"available"`
	Binary    string `json:"binary"`
	Version   string `json:"version"`
	Error     string `json:"error"`
	// Platform is the platform the app runs on, such as "darwin/arm64"; the UI uses it to show the
	// install instructions for that system.
	Platform string `json:"platform"`
	// Download is the Lima that the app can download when no limactl is found; nil when there is
	// no downloadable version for this platform.
	Download *LimaDownload `json:"download"`
	// Installing means Lima is being downloaded or installed; progress is pushed as events.
	Installing bool `json:"installing"`
}

// InstanceService gives the frontend queries on instances, start / stop / delete, and live
// pushes of state changes.
type InstanceService struct {
	// client is nil until limactl is found. InstallLima may set it while the app is running, so it
	// is read and written with mu held; once ready has returned nil it can be used directly.
	client  *lima.Client
	initErr error
	emit    func(name string, data any)

	// The following are set in ServiceStartup and never change afterwards.
	// baseCtx lives as long as the app; the background loops and the download derive from it.
	baseCtx context.Context
	// limaDir is the directory holding the Lima that the app downloaded itself.
	limaDir string
	// release is the Lima that can be downloaded; a non-nil releaseErr means the release
	// information the user supplied is wrong, and no download is offered.
	release    lima.Release
	releaseErr error
	// ignoreSystemLima set to true means a limactl installed on the system is not used.
	ignoreSystemLima bool
	// openTerminal runs a command in the system terminal; tests replace it.
	openTerminal func(argv []string) error
	// memberOf returns the name of the Kubernetes cluster an instance belongs to, or an empty
	// string when it belongs to none. The instance service itself knows nothing about clusters;
	// ClusterService plugs this in when it is created.
	memberOf func(instance string) string

	cancel    context.CancelFunc
	wg        sync.WaitGroup
	refreshCh chan struct{}

	mu         sync.Mutex
	operations map[string]string
	// progress holds the latest start progress of each instance; it is cleared when the operation
	// ends.
	progress map[string]Progress
	// installCancel is non-nil while Lima is being downloaded; calling it cancels the download.
	installCancel context.CancelFunc
	// closed is true once the app has started to quit; no background loop is started after that.
	closed   bool
	lastSent []byte
	// settings are the user's preferences and settingsPath the file they are saved in; without a
	// path they are not saved. Read and written with mu held.
	settings     Settings
	settingsPath string
	// switchMu makes changes of the limactl in use take turns; switching is true while one is
	// under way, during which no operation may begin.
	switchMu  sync.Mutex
	switching bool
	// dirs caches instance name -> instance directory and is refreshed with the instance list.
	dirs map[string]string

	terms terminals
}

// NewInstanceService creates the service; looking for limactl is left to ServiceStartup.
func NewInstanceService() *InstanceService {
	return &InstanceService{
		emit: func(name string, data any) {
			application.Get().Event.Emit(name, data)
		},
		openTerminal: launchTerminal,
		memberOf:     func(string) string { return "" },
		baseCtx:      context.Background(),
		release:      lima.DefaultRelease,
		settings:     defaultSettings(),
		refreshCh:    make(chan struct{}, 1),
		operations:   map[string]string{},
		progress:     map[string]Progress{},
		dirs:         map[string]string{},
		terms:        terminals{sessions: map[string]*terminalSession{}},
	}
}

// ServiceStartup is called by Wails when the app starts. Not finding limactl does not fail the
// start: the window still opens, and Info tells the user why.
func (s *InstanceService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.baseCtx = ctx
	s.configureLima()
	s.configureSettings()
	client, err := s.findClient()
	if err != nil {
		s.initErr = err
		log.Printf("limactl unavailable: %v", err)
		return nil
	}
	s.startLoops(ctx, client)
	return nil
}

// ServiceShutdown is called by Wails when the app quits; it ends the event stream child
// process and the background loops.
func (s *InstanceService) ServiceShutdown() error {
	s.mu.Lock()
	s.closed = true
	cancel, installCancel := s.cancel, s.installCancel
	s.mu.Unlock()
	if installCancel != nil {
		installCancel()
	}
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()

	// The shells of the embedded terminals have to end too, or they would be left behind as
	// orphans.
	ctx, cancel := context.WithTimeout(context.Background(), terminalCloseTimeout)
	defer cancel()
	s.terms.closeAll(ctx)
	return nil
}

func (s *InstanceService) startLoops(ctx context.Context, client *lima.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startLoopsLocked(ctx, client)
}

// startLoopsLocked has to be called with mu held.
func (s *InstanceService) startLoopsLocked(ctx context.Context, client *lima.Client) {
	s.client = client
	ctx, s.cancel = context.WithCancel(ctx)
	s.wg.Add(2)
	go func() {
		defer s.wg.Done()
		s.watchLoop(ctx)
	}()
	go func() {
		defer s.wg.Done()
		s.refreshLoop(ctx)
	}()
}

// Info returns the path and version of limactl, or the reason when it is not available.
func (s *InstanceService) Info(ctx context.Context) Info {
	s.mu.Lock()
	client, initErr, installing := s.client, s.initErr, s.installCancel != nil
	s.mu.Unlock()

	info := Info{Platform: runtime.GOOS + "/" + runtime.GOARCH}
	if client == nil {
		info.Error = errString(initErr)
		info.Download = s.limaDownload()
		info.Installing = installing
		if s.releaseErr != nil {
			info.Error = fmt.Sprintf("%s; %v", info.Error, s.releaseErr)
		}
		return info
	}
	info.Binary = client.Binary()
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	version, err := client.Version(ctx)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Available = true
	info.Version = version
	return info
}

// List returns the current snapshot of the instances.
func (s *InstanceService) List(ctx context.Context) (Snapshot, error) {
	if err := s.ready(); err != nil {
		return Snapshot{}, err
	}
	return s.snapshot(ctx)
}

// Start starts the instance and blocks until limactl returns.
func (s *InstanceService) Start(ctx context.Context, name string) error {
	return s.runOperation(ctx, name, opStarting, startTimeout, func(ctx context.Context) error {
		return s.client.Start(ctx, name)
	})
}

// Stop stops the instance.
func (s *InstanceService) Stop(ctx context.Context, name string, force bool) error {
	return s.runOperation(ctx, name, opStopping, opTimeout, func(ctx context.Context) error {
		return s.client.Stop(ctx, name, force)
	})
}

// Restart restarts the instance.
func (s *InstanceService) Restart(ctx context.Context, name string) error {
	return s.runOperation(ctx, name, opRestarting, startTimeout, func(ctx context.Context) error {
		return s.client.Restart(ctx, name)
	})
}

// Delete deletes the instance and its disk, which cannot be undone; the caller is responsible
// for asking the user first.
func (s *InstanceService) Delete(ctx context.Context, name string, force bool) error {
	return s.runOperation(ctx, name, opDeleting, opTimeout, func(ctx context.Context) error {
		return s.client.Delete(ctx, name, force)
	})
}

// runOperation makes sure an instance has only one operation at a time, and pushes the latest
// state to the frontend before and after it.
func (s *InstanceService) runOperation(ctx context.Context, name, op string, timeout time.Duration, fn func(context.Context) error) error {
	if err := s.ready(); err != nil {
		return err
	}
	if err := lima.ValidateName(name); err != nil {
		return err
	}
	if err := s.beginOperation(name, op); err != nil {
		return err
	}
	s.requestRefresh()
	defer func() {
		s.endOperation(name)
		s.requestRefresh()
	}()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return fn(ctx)
}

func (s *InstanceService) beginOperation(name, op string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, busy := s.operations[name]; busy {
		return fmt.Errorf("instance %q is busy (%s)", name, current)
	}
	s.operations[name] = op
	// Progress left over from the previous operation has nothing to do with this one.
	delete(s.progress, name)
	return nil
}

func (s *InstanceService) endOperation(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.operations, name)
	delete(s.progress, name)
}

// busy reports whether any instance has an operation in progress.
func (s *InstanceService) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.operations) > 0
}

func (s *InstanceService) ready() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.switching {
		return errSwitchingLimactl
	}
	if s.client == nil {
		if s.initErr != nil {
			return s.initErr
		}
		return errors.New("instance service is not started")
	}
	return nil
}

func (s *InstanceService) snapshot(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	instances, err := s.client.List(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	s.rememberDirs(instances)

	s.mu.Lock()
	defer s.mu.Unlock()
	operations := make(map[string]string, len(s.operations))
	progress := make(map[string]Progress, len(s.operations))
	for name, op := range s.operations {
		operations[name] = op
		if p, ok := s.progress[name]; ok {
			progress[name] = p
		}
	}
	return Snapshot{Instances: instances, Operations: operations, Progress: progress}, nil
}

// requestRefresh asks the background loop to fetch the instance list again; a request that is
// already pending is not queued twice.
func (s *InstanceService) requestRefresh() {
	select {
	case s.refreshCh <- struct{}{}:
	default:
	}
}

// refreshLoop fetches the instance list on a refresh request or when the poll is due, and
// pushes it only when something changed.
func (s *InstanceService) refreshLoop(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	s.refresh(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.refreshCh:
			// Wait a moment, so that requests following right behind are merged into one refresh.
			select {
			case <-ctx.Done():
				return
			case <-time.After(refreshDebounce):
			}
			select {
			case <-s.refreshCh:
			default:
			}
		}
		s.refresh(ctx)
	}
}

func (s *InstanceService) refresh(ctx context.Context) {
	snap, err := s.snapshot(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("refresh instances: %v", err)
		}
		return
	}
	data, err := json.Marshal(snap)
	if err != nil {
		log.Printf("marshal snapshot: %v", err)
		return
	}

	s.mu.Lock()
	changed := !bytes.Equal(data, s.lastSent)
	if changed {
		s.lastSent = data
	}
	s.mu.Unlock()

	if changed {
		s.emit(eventInstancesChanged, snap)
	}
}

// watchLoop keeps the `limactl watch` event stream alive and reconnects with a backoff when
// the process exits unexpectedly.
func (s *InstanceService) watchLoop(ctx context.Context) {
	backoff := watchBackoffMin
	for {
		started := time.Now()
		err := s.client.Watch(ctx, s.handleEvent)
		if ctx.Err() != nil {
			return
		}
		// Having run steadily for a while means this is not a persistent failure, so the backoff is
		// reset.
		if time.Since(started) > watchBackoffMax {
			backoff = watchBackoffMin
		}
		log.Printf("limactl watch exited: %v; retrying in %s", err, backoff)

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, watchBackoffMax)
	}
}

func (s *InstanceService) handleEvent(ev lima.Event) {
	if p := ev.Event.Status.RequirementProgress; p != nil {
		progress := Progress{
			Instance:    ev.Instance,
			Step:        p.Step,
			Total:       p.Total,
			Description: p.Description,
			Done:        p.Done,
		}
		s.mu.Lock()
		// Only instances that this app is operating on are recorded; one started elsewhere (on the
		// command line) has no "operation ended" to clear it.
		if _, busy := s.operations[ev.Instance]; busy {
			s.progress[ev.Instance] = progress
		}
		s.mu.Unlock()
		s.emit(eventInstanceProgress, progress)
	}
	s.requestRefresh()
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
