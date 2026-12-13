package dispatch

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/github"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/jsonstate"
)

// Config is how the dispatch runs.
type Config struct {
	// Store keeps the machines and jobs and the GitHub App: the hub's
	// database. Without it, StatePath keeps the machines and jobs
	// (dispatch.json; empty keeps none) and AppPath the GitHub App
	// (github-app.json).
	Store     Store
	StatePath string
	AppPath   string
	// Secret is the hub's: the launchers sign their events and token
	// requests with it.
	Secret string
	// DispatchToken lets a client (the GitHub workflow's runner) call
	// POST /api/dispatch alone.
	DispatchToken string
	GitHub        *github.Client
	// HTTP reaches the launchers; nil is newLauncherClient's, which only
	// connects to the addresses a launcher may have (launcher.go).
	HTTP *http.Client
	// AllowLoopback lets a launcher's URL be a loopback address, for a
	// launcher on the hub's machine that joined it by localhost
	// (--allow-loopback-launchers).
	AllowLoopback bool
	Logger        *slog.Logger
	Now           func() time.Time
	Location      *time.Location
}

// Service is the dispatch.
type Service struct {
	config Config
	logger *slog.Logger
	gh     *github.Client
	// noWorkflows are the repositories the hub said can't take a job's
	// change to .github/workflows/ yet, so it says so once each.
	noWorkflows sync.Map
	// machines keeps whether a run's AgentAPI is on its machine.
	machines *machines

	mu         sync.Mutex
	hosts      map[string]*Host
	jobs       map[string]*Job
	deliveries map[string]time.Time
	app        *github.App
	// states are the GitHub setup's pending states, until they expire.
	states map[string]time.Time
	// tokenRequests are the launchers' token requests taken, by delivery
	// ID, so a copy isn't answered.
	tokenRequests map[string]time.Time
	// subs are the subscribers to the machines and jobs (Subscribe), and
	// onlineSeen whether each machine was online as they last read it
	// (CheckOnline).
	subs       map[chan struct{}]struct{}
	onlineSeen map[string]bool
	// boardVersion counts the changes the subscribers were told of, and
	// board is the board marshalled at one of them (BoardJSON).
	boardVersion uint64
	board        struct {
		data    []byte
		version uint64
	}
	// jobLocks serialize the dispatches of a job, by the key's hash: a
	// fixed set, so they don't grow with the jobs.
	jobLocks [64]sync.Mutex
	// attempts are the starts the hub hasn't heard the end of, by job
	// key, kept in dispatch.json; running those a goroutine of this hub
	// calls the launcher for now (runStart), which ctx ends on Close and
	// starts waits for.
	attempts map[string]*startAttempt
	running  map[string]*startAttempt
	ctx      context.Context
	cancel   context.CancelFunc
	starts   sync.WaitGroup
	// reserved, when set, runs once a start reserved its job's place, before
	// it goes on: the package's tests' seam for what happens meanwhile.
	reserved func()

	// persist writes the state file in the background (saveLocked marks
	// it); nil keeps none. writeState is the package's disk seam;
	// production uses jsonstate.WriteFile.
	persist    StateWriter
	writeState func(string, []byte) error
	closeOnce  sync.Once
}

// Timings.
const (
	// deliveryTTL is how long a dispatch's delivery ID counts.
	deliveryTTL = 24 * time.Hour
	// keepJobs is how long an ended or failed job stays, for its spend.
	keepJobs = 30 * 24 * time.Hour
	// writeDelay gathers the changes of the state file into one write.
	writeDelay = 200 * time.Millisecond
	// missedHeartbeats a machine may miss before it counts as offline.
	missedHeartbeats = 3
	// startTimeout bounds a start on a launcher, which clones or fetches
	// and waits for the job's AgentAPI within hostapi.StartTimeout.
	startTimeout = hostapi.StartTimeout + 2*time.Minute
	// callTimeout bounds the other calls to a launcher.
	callTimeout = 2 * time.Minute
)

// New returns the dispatch of config, with what it kept.
func New(config Config) (*Service, error) {
	if config.Logger == nil {
		config.Logger = slog.New(slog.DiscardHandler)
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Location == nil {
		config.Location = time.Local
	}
	if config.GitHub == nil {
		config.GitHub = github.NewClient()
	}
	if config.HTTP == nil {
		// Each call has its deadline (callLauncher): a start takes longer
		// than the others.
		config.HTTP = newLauncherClient(config.AllowLoopback)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		ctx: ctx, cancel: cancel, attempts: map[string]*startAttempt{}, running: map[string]*startAttempt{},
		config: config, logger: config.Logger, gh: config.GitHub,
		hosts: map[string]*Host{}, jobs: map[string]*Job{}, deliveries: map[string]time.Time{},
		states: map[string]time.Time{}, tokenRequests: map[string]time.Time{},
		subs: map[chan struct{}]struct{}{}, onlineSeen: map[string]bool{},
		writeState: jsonstate.WriteFile,
		machines:   newMachines(config.Now),
	}
	if config.Store != nil {
		return s, s.openStore(config.Store)
	}
	if config.StatePath != "" {
		data, err := os.ReadFile(config.StatePath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err := s.loadState(config.StatePath, data); err != nil {
			return nil, err
		}
	}
	if config.AppPath != "" {
		app, err := LoadApp(config.AppPath)
		if err != nil {
			return nil, err
		}
		s.app = app
	}
	if config.StatePath != "" {
		s.persist = s.newWriter(writeDelay)
	}
	return s, nil
}

// Store keeps the dispatch's machines and jobs, and the GitHub App, as the
// JSON of dispatch.json and github-app.json: the hub's database.
type Store interface {
	// LoadState returns the machines and jobs StateWriter last wrote; nil
	// when there are none.
	LoadState() ([]byte, error)
	// StateWriter returns what writes them from snapshot in the
	// background, within delay of a Mark.
	StateWriter(snapshot func() ([]byte, error), delay time.Duration) StateWriter
	// LoadApp returns the GitHub App; nil when there is none.
	LoadApp() ([]byte, error)
	// SaveApp keeps the GitHub App at once; nil removes it.
	SaveApp(data []byte) error
}

// StateWriter writes the machines and jobs in the background.
type StateWriter interface {
	Mark()
	Flush() error
	Close() error
}

// openStore takes what store keeps.
func (s *Service) openStore(store Store) error {
	data, err := store.LoadState()
	if err != nil {
		return err
	}
	if err := s.loadState("the dispatch's machines and jobs", data); err != nil {
		return err
	}
	app, err := store.LoadApp()
	if err != nil {
		return err
	}
	if app != nil {
		if s.app, err = parseApp("the GitHub App", app); err != nil {
			return err
		}
	}
	s.persist = store.StateWriter(s.snapshot, writeDelay)
	return nil
}
