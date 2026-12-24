package commands

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"

	"app/loadgen"
	"app/loadtest"
)

const (
	sampleInterval = 50 * time.Millisecond
	startTimeout   = 30 * time.Second
	arrivalTimeout = 2 * time.Minute
	stopTimeout    = 30 * time.Second

	storedTarget  = time.Second
	visibleTarget = 2 * time.Second
	backlogTarget = time.Minute
	memoryTarget  = 256
)

// MeasurePipeline runs a load test in databases of its own and compares the
// result with the targets in the spec.
type MeasurePipeline struct {
	rate, workers int
	duration      time.Duration
	dashboard     bool
}

func (*MeasurePipeline) Name() string { return "pipeline:measure" }
func (*MeasurePipeline) Description() string {
	return "Load test the pipeline in temporary databases and check its targets"
}

func (m *MeasurePipeline) Flags(flags *flag.FlagSet) {
	flags.IntVar(&m.rate, "rate", 1000, "Commit this many `movements` per second")
	flags.DurationVar(&m.duration, "duration", time.Minute, "Run for this `long`, such as 10m")
	flags.IntVar(&m.workers, "workers", 4, "Run the pipeline with this many `workers`")
	flags.BoolVar(&m.dashboard, "dashboard", false, "Also measure when movements show on the dashboard, in Chromium")
}

func (m *MeasurePipeline) Run(ctx context.Context, c *console.Console) (err error) {
	bench, err := newBench(ctx, m.dashboard)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, bench.close()) }()

	pipeline, err := bench.start("pipeline:run", fmt.Sprintf("--workers=%d", m.workers))
	if err != nil {
		return err
	}
	if err := waitFor(ctx, startTimeout, "the pipeline to start", func() bool {
		return bench.count(ctx, "select count(*) from pipeline_health") > 0
	}); err != nil {
		return errors.Join(err, pipeline.problem())
	}

	var browser *watcher
	if m.dashboard {
		if browser, err = bench.watch(ctx); err != nil {
			return err
		}
	}

	c.Line(fmt.Sprintf("Committing %d movements per second for %s, with %d workers.", m.rate, m.duration, m.workers))
	stored := bench.sample(ctx)
	log := &bytes.Buffer{}
	result, err := loadgen.Run(ctx, bench.ledger, bench.name, realisticLoad(m.rate, m.duration, 20), log)
	if err != nil {
		return err
	}
	finished := time.Now()

	arrived := waitFor(ctx, arrivalTimeout, "every movement to be stored", func() bool {
		return stored.latest().Count >= result.Committed
	})
	backlog := stored.latest().At.Sub(finished)
	if arrived == nil && browser != nil {
		arrived = waitFor(ctx, startTimeout, "every movement to show on the dashboard", func() bool {
			return browser.latest().Count >= result.Committed
		})
	}
	stored.stop()
	if arrived != nil {
		return errors.Join(arrived, pipeline.problem())
	}

	memory, err := pipeline.stop()
	if err != nil {
		return err
	}
	commits, err := loadtest.ReadCommits(log)
	if err != nil {
		return err
	}
	storedDelays, err := loadtest.Measure(commits, stored.all())
	if err != nil {
		return fmt.Errorf("measuring when movements were stored: %w", err)
	}

	checks := targets{}
	checks.add("Committed per second", fmt.Sprintf("%.0f", result.Rate()), fmt.Sprintf("%d, within 5%%", m.rate),
		result.Rate() >= 0.95*float64(m.rate) && result.Rate() <= 1.05*float64(m.rate))
	checks.delays("Commit to stored", storedDelays, storedTarget)
	if browser != nil {
		visible, err := loadtest.Measure(commits, browser.all())
		if err != nil {
			return fmt.Errorf("measuring when movements were visible: %w", err)
		}
		checks.delays("Commit to visible", visible, visibleTarget)
	}
	checks.add("Backlog cleared after the load", seconds(max(0, backlog)), "60 s", backlog <= backlogTarget)
	if memory > 0 {
		checks.add("Peak pipeline memory", fmt.Sprintf("%d MB", memory), fmt.Sprintf("under %d MB", memoryTarget), memory < memoryTarget)
	}

	output, reconcileErr := bench.command(ctx, "pipeline:reconcile").CombinedOutput()
	rows := bench.count(ctx, "select count(*) from movements")
	accurate := reconcileErr == nil && strings.Contains(string(output), "0 differences.") && rows == result.Committed
	checks.add("Stored movements", fmt.Sprintf("%d of %d", rows, result.Committed), "all, 0 differences", accurate)
	if !accurate {
		c.Line(string(output))
	}

	c.Line(checks.table())
	if len(checks.missed) > 0 {
		return fmt.Errorf("missed: %s", strings.Join(checks.missed, ", "))
	}
	c.Success("Every target was met.")

	return nil
}

// targets collects results as a Markdown table, ready for docs/RESULTS.md.
type targets struct {
	rows, missed []string
}

func (t *targets) add(name, result, target string, met bool) {
	outcome := "met"
	if !met {
		outcome = "**missed**"
		t.missed = append(t.missed, name)
	}
	t.rows = append(t.rows, fmt.Sprintf("| %s | %s | %s | %s |", name, result, target, outcome))
}

func (t *targets) delays(name string, delays loadtest.Delays, target time.Duration) {
	t.add(name+", p95", seconds(delays.P95), seconds(target), delays.P95 <= target)
	t.rows = append(t.rows, fmt.Sprintf("| %s, median and longest | %s and %s | | |", name, seconds(delays.Median), seconds(delays.Longest)))
}

func (t *targets) table() string {
	return "\n| Measure | Result | Target | |\n| --- | --- | --- | --- |\n" + strings.Join(t.rows, "\n") + "\n"
}

func seconds(d time.Duration) string { return fmt.Sprintf("%.2f s", d.Seconds()) }

// bench is a test ledger and a PostgreSQL database that exist for one run.
type bench struct {
	name        string
	ledger      *sql.DB
	server      *sql.DB
	store       *db.DB
	environment []string
	address     string
	cleanups    []func() error
}

func newBench(ctx context.Context, dashboard bool) (_ *bench, err error) {
	settings := config.From(ctx)
	ledgerURL, err := url.Parse(settings.Database.Connections["ledger"].URL)
	if err != nil || ledgerURL.Host == "" {
		return nil, errors.New("set LEDGER_ADMIN_URL to a MySQL server for tests first")
	}
	storeURL, err := url.Parse(settings.Database.URL)
	if err != nil || !strings.HasPrefix(storeURL.Scheme, "postgres") {
		return nil, errors.New("DATABASE_URL isn't a PostgreSQL URL")
	}

	b := &bench{
		name:    "agos_load_" + strings.ToLower(rand.Text()[:12]),
		ledger:  db.From(db.Connection(ctx, "ledger")).Pool(),
		server:  db.From(ctx).Pool(),
		address: fmt.Sprintf("http://localhost:%d", settings.Server.Port),
	}
	ledgerURL.User, ledgerURL.Path = url.UserPassword(b.name, rand.Text()), "/"+b.name
	storeURL.Path = "/" + b.name
	broadcasts := "discard"
	if dashboard {
		broadcasts = "reverb"
	}
	b.environment = append(os.Environ(),
		"DATABASE_URL="+storeURL.String(), "SUKI_DATABASE_URL="+ledgerURL.String(), "BROADCAST_CONNECTION="+broadcasts)

	defer func() {
		if err != nil {
			err = errors.Join(err, b.close())
		}
	}()

	if _, err := b.server.ExecContext(ctx, "create database "+b.name); err != nil {
		return nil, err
	}
	b.cleanUp(b.server, "drop database "+b.name+" with (force)")
	b.cleanUp(b.ledger, "drop user if exists '"+b.name+"'@'%'")
	b.cleanUp(b.ledger, "drop database if exists "+b.name)

	steps := [][]string{{"migrate", "--force"}, {"ledger:create"}}
	if dashboard {
		steps = append(steps, []string{"db:seed", "--force"})
	}
	for _, step := range steps {
		if output, err := b.command(ctx, step...).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("running %s: %w\n%s", step[0], err, output)
		}
	}

	b.store, err = db.Open(db.Config{URL: storeURL.String(), MaxConnections: 2}, postgres.Driver)
	if err != nil {
		return nil, err
	}
	b.cleanups = append(b.cleanups, b.store.Close)

	return b, nil
}

func (b *bench) cleanUp(server *sql.DB, statement string) {
	b.cleanups = append(b.cleanups, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
		defer cancel()
		_, err := server.ExecContext(ctx, statement)

		return err
	})
}

// close stops what is still running and drops both databases, last step first.
func (b *bench) close() error {
	var errs []error
	for len(b.cleanups) > 0 {
		last := len(b.cleanups) - 1
		errs = append(errs, b.cleanups[last]())
		b.cleanups = b.cleanups[:last]
	}

	return errors.Join(errs...)
}

func (b *bench) command(ctx context.Context, arguments ...string) *exec.Cmd {
	path, err := os.Executable()
	command := exec.CommandContext(ctx, path, arguments...)
	command.Env = b.environment
	command.Err = err

	return command
}

func (b *bench) count(ctx context.Context, query string) (count int) {
	if err := b.store.Pool().QueryRowContext(ctx, query).Scan(&count); err != nil {
		return -1
	}

	return count
}

// child is another copy of this program, such as the pipeline.
type child struct {
	command *exec.Cmd
	output  *bytes.Buffer
	exited  chan struct{}
}

func (b *bench) start(arguments ...string) (*child, error) {
	// Not tied to ctx, so Ctrl+C still lets close stop it cleanly...
	started := &child{command: b.command(context.Background(), arguments...), output: &bytes.Buffer{}, exited: make(chan struct{})}
	started.command.Stdout, started.command.Stderr = started.output, started.output
	if err := started.command.Start(); err != nil {
		return nil, err
	}
	go func() {
		_ = started.command.Wait()
		close(started.exited)
	}()
	b.cleanups = append(b.cleanups, func() error {
		_, err := started.stop()

		return err
	})

	return started, nil
}

// stop returns the most memory the process used, in megabytes.
func (c *child) stop() (int, error) {
	select {
	case <-c.exited:
	default:
		_ = c.command.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-c.exited:
	case <-time.After(stopTimeout):
		_ = c.command.Process.Kill()
		<-c.exited
	}

	if !c.command.ProcessState.Success() {
		return 0, fmt.Errorf("%s stopped with %s:\n%s", c.command.Args[1], c.command.ProcessState, c.output)
	}

	return peakMemory(c.command.ProcessState), nil
}

func (c *child) problem() error {
	_, err := c.stop()

	return cmp.Or(err, fmt.Errorf("%s printed:\n%s", c.command.Args[1], c.output))
}

// samples collects how many movements have arrived. A sample is taken after
// they were seen, so it is never early.
type samples struct {
	mu   sync.Mutex
	list []loadtest.Sample
	stop func()
}

func (s *samples) add(sample loadtest.Sample) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, sample)
}

func (s *samples) all() []loadtest.Sample {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.list
}

func (s *samples) latest() loadtest.Sample {
	if all := s.all(); len(all) > 0 {
		return all[len(all)-1]
	}

	return loadtest.Sample{}
}

// sample counts stored movements through the minute totals. They are saved in
// the same transaction as the movements, and are far quicker to add up.
func (b *bench) sample(ctx context.Context) *samples {
	ctx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	taken := &samples{stop: func() { cancel(); <-stopped }}
	b.cleanups = append(b.cleanups, func() error { taken.stop(); return nil })

	go func() {
		defer close(stopped)
		for ctx.Err() == nil {
			count := b.count(ctx, "select coalesce(sum(movement_count), 0) from minute_totals")
			if count > taken.latest().Count {
				taken.add(loadtest.Sample{At: time.Now(), Count: count})
			}
			time.Sleep(sampleInterval)
		}
	}()

	return taken
}

// watcher is a browser that has the dashboard open.
type watcher struct {
	samples
}

func (b *bench) watch(ctx context.Context) (*watcher, error) {
	if response, err := http.Get(b.address + "/up"); err == nil {
		response.Body.Close()

		return nil, fmt.Errorf("something is already running at %s: stop it first", b.address)
	}
	reverb, err := b.start("reverb:start")
	if err != nil {
		return nil, err
	}
	web, err := b.start()
	if err != nil {
		return nil, err
	}
	if err := waitFor(ctx, startTimeout, "the web app to start", func() bool {
		response, err := http.Get(b.address + "/up")
		if err != nil {
			return false
		}
		response.Body.Close()

		return response.StatusCode == http.StatusOK
	}); err != nil {
		return nil, errors.Join(err, web.problem())
	}
	select {
	case <-reverb.exited:
		return nil, reverb.problem()
	default:
	}

	// The account is the one that db:seed adds...
	command := exec.Command("node", filepath.Join("scripts", "watch-dashboard.mjs"), b.address, "test@example.com", "password")
	problems := &bytes.Buffer{}
	command.Stderr = problems
	input, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, err
	}

	watching, ended := &watcher{}, make(chan struct{})
	go func() {
		defer close(ended)
		for lines := bufio.NewScanner(output); lines.Scan(); {
			read, err := loadtest.ReadSamples(io.MultiReader(strings.NewReader("at_ms,count\n"), strings.NewReader(lines.Text())))
			if err == nil && len(read) == 1 {
				watching.add(read[0])
			}
		}
	}()
	b.cleanups = append(b.cleanups, func() error {
		input.Close()
		select {
		case <-ended:
		case <-time.After(stopTimeout):
			_ = command.Process.Kill()
		}

		return command.Wait()
	})

	if err := waitFor(ctx, startTimeout, "the dashboard to open in Chromium", func() bool { return len(watching.all()) > 0 }); err != nil {
		return nil, fmt.Errorf("%w (is it installed? run `npx playwright install chromium`)\n%s", err, problems)
	}

	return watching, nil
}

func waitFor(ctx context.Context, limit time.Duration, what string, done func() bool) error {
	for deadline := time.Now().Add(limit); !done(); {
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("gave up waiting for %s after %s", what, limit)
		}
		time.Sleep(20 * time.Millisecond)
	}

	return nil
}

func realisticLoad(rate int, duration time.Duration, writers int) loadgen.Options {
	return loadgen.Options{
		Rate:          rate,
		Duration:      duration,
		Writers:       writers,
		RollbackShare: 0.01,
		DelayShare:    0.01,
		MinDelay:      100 * time.Millisecond,
		MaxDelay:      500 * time.Millisecond,
	}
}
