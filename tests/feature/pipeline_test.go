package feature_test

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"

	"app/loadgen"
	"app/pipeline"
)

func TestAKilledPipelineNeverLosesOrRepeatsAMovement(t *testing.T) {
	test := newPipelineTest(t)
	test.loadLedger(t, 4000)

	t.Run("while a batch is being written", func(t *testing.T) {
		release := test.lock(t, "movements")
		process := test.start(t, "--batch=500")
		test.waitUntil(t, "a batch is waiting to be written", test.blocked)
		process.kill(t)
		release()

		if rows := test.stored(t, "movements"); rows != 0 {
			t.Errorf("%d movements were stored by a batch that never committed", rows)
		}
	})

	t.Run("after a batch is stored but before the checkpoint moves", func(t *testing.T) {
		release := test.lock(t, "pipeline_checkpoint")
		process := test.start(t, "--batch=500")
		test.waitUntil(t, "a batch is stored", func() bool {
			return test.stored(t, "movements") > 0 && test.blocked()
		})
		process.kill(t)
		release()

		if test.stored(t, "pipeline_checkpoint") != 0 {
			t.Error("the checkpoint moved, so nothing would be read twice")
		}
	})

	process := test.start(t, "--batch=500")
	test.waitUntil(t, "every movement is stored", func() bool {
		return test.stored(t, "movements") >= test.count(t, "stock_movements")
	})
	process.stop(t)
	test.assertCopied(t)
	test.reconcile(t).assertClean(t)
}

func TestTheQueueNeverPassesItsLimit(t *testing.T) {
	test := newPipelineTest(t)
	test.loadLedger(t, 4000)

	const workers, batchSize, queueSize = 2, 100, 3
	// The workers' batches, the queue, and the batch the reader is holding...
	const limit = (workers + queueSize + 1) * batchSize

	release := test.lock(t, "movements")
	p := test.run(t, test.store, pipeline.Config{Workers: workers, BatchSize: batchSize, QueueSize: queueSize})

	test.waitUntil(t, "the queue is full", func() bool { return p.Stats().Read == limit })
	for range 20 {
		time.Sleep(50 * time.Millisecond)
		if stats := p.Stats(); stats.Read != limit || stats.Saved != 0 {
			t.Fatalf("with writes stopped, the pipeline holds %d movements, want %d", stats.Read-stats.Saved, limit)
		}
	}

	release()
	for !test.isCopied(t) {
		if stats := p.Stats(); stats.Read-stats.Saved > limit {
			t.Fatalf("the pipeline holds %d movements, want at most %d", stats.Read-stats.Saved, limit)
		}
		time.Sleep(5 * time.Millisecond)
	}
	test.assertCopied(t)
}

func TestTheBacklogClearsAfterADatabaseOutage(t *testing.T) {
	test := newPipelineTest(t)
	proxy := newProxy(t, test.storeURL)
	throughProxy := openStore(t, proxy.url)

	test.loadLedger(t, 500)
	test.run(t, throughProxy, pipeline.Config{Workers: 4, BatchSize: 100, QueueSize: 8})
	test.waitUntil(t, "the first movements are stored", func() bool { return test.isCopied(t) })

	proxy.stop()
	test.load(t, outOfOrder)
	time.Sleep(time.Second)
	if test.isCopied(t) {
		t.Fatal("movements were stored during the outage")
	}

	proxy.listen(t)
	test.waitUntil(t, "the backlog is stored", func() bool { return test.isCopied(t) })
	test.assertCopied(t)
}

func TestAStopSignalFinishesQueuedBatches(t *testing.T) {
	test := newPipelineTest(t)
	test.loadLedger(t, 2000)

	release := test.lock(t, "movements")
	process := test.start(t, "--batch=100", "--workers=1", "--queue=5")
	test.waitUntil(t, "a batch is waiting to be written", test.blocked)
	time.Sleep(500 * time.Millisecond)
	if err := process.command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	release()
	process.wait(t)

	// One batch was being saved and five were queued when the signal came...
	var checkpoint int
	if err := test.store.QueryRowContext(t.Context(), "select count(*) from movements where id <= (select last_movement_id from pipeline_checkpoint)").Scan(&checkpoint); err != nil {
		t.Fatal(err)
	}
	if rows := test.stored(t, "movements"); rows != 600 || checkpoint != 600 {
		t.Errorf("%d movements were stored and %d are behind the checkpoint, want 600", rows, checkpoint)
	}
}

func TestAnInvalidRowIsSetAsideAndTheRestContinue(t *testing.T) {
	test := newPipelineTest(t)
	test.addMovement(t)
	test.exec(t, "alter table "+test.database+".stock_movements drop check stock_movements_type_check")
	test.exec(t, "insert into "+test.database+".stock_movements (product_id, warehouse_id, qty, type, created_by, created_at) values (1, 1, 7, 'gift', 1, now())")
	test.exec(t, "insert into "+test.database+".stock_movements (product_id, warehouse_id, qty, type, created_by, created_at) values (1, 1, -2, 'shipment', 1, now())")

	test.run(t, test.store, pipeline.Config{Workers: 1, BatchSize: 100, QueueSize: 1})
	test.waitUntil(t, "the valid movements are stored", func() bool { return test.stored(t, "movements") == 2 })

	var kind, reason string
	if err := test.store.QueryRowContext(t.Context(), "select raw->>'type', reason from rejected_movements").Scan(&kind, &reason); err != nil {
		t.Fatal(err)
	}
	if kind != "gift" || !strings.Contains(reason, "unknown") {
		t.Errorf("the rejected row has the type %q and reason %q", kind, reason)
	}
}

func TestThePipelineRefusesToStartOnAnUnsafeLedger(t *testing.T) {
	for name, unsafe := range map[string]struct{ statement, message string }{
		"a login that can write": {"grant insert on %d.stock_movements to '%u'@'%'", "must only be able to read"},
		"a renamed column":       {"alter table %d.stock_movements rename column reference_id to source_id", "no longer has the columns Agos reads: reference_id"},
	} {
		t.Run(name, func(t *testing.T) {
			test := newPipelineTest(t)
			test.exec(t, strings.NewReplacer("%d", test.database, "%u", test.user).Replace(unsafe.statement))

			p := test.pipeline(t, test.store, pipeline.Config{Workers: 1, BatchSize: 1, QueueSize: 1})
			if err := p.Run(t.Context()); err == nil || !strings.Contains(err.Error(), unsafe.message) {
				t.Errorf("the pipeline returned %v, want an error with %q", err, unsafe.message)
			}
		})
	}
}

// pipelineTest is a test ledger with a PostgreSQL store of its own. The
// pipeline commits, so it can't share the transaction other tests run in.
type pipelineTest struct {
	*ledgerTest
	store    *sql.DB
	storeURL string
}

func newPipelineTest(t *testing.T) *pipelineTest {
	t.Helper()

	test := newLedgerTest(t)
	test.client.Command("ledger:create").AssertSuccessful()

	address, err := url.Parse(config.From(test.client.Context()).Database.URL)
	if err != nil {
		t.Fatal(err)
	}
	server := db.From(test.client.Context()).Pool()
	if _, err := server.ExecContext(t.Context(), "create database "+test.database); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := server.ExecContext(context.Background(), "drop database "+test.database+" with (force)"); err != nil {
			t.Errorf("cleaning up: %v", err)
		}
	})
	address.Path = "/" + test.database

	created := &pipelineTest{ledgerTest: test, storeURL: address.String()}
	created.store = openStore(t, created.storeURL)
	if output, err := created.command(t, "migrate", "--force").CombinedOutput(); err != nil {
		t.Fatalf("migrating: %v\n%s", err, output)
	}

	return created
}

func openStore(t *testing.T, address string) *sql.DB {
	t.Helper()

	store, err := db.Open(db.Config{URL: address}, postgres.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	return store.Pool()
}

func (p *pipelineTest) pipeline(t *testing.T, store *sql.DB, settings pipeline.Config) *pipeline.Pipeline {
	t.Helper()

	settings.Source, settings.SourceName, settings.Store = p.reader, p.database, store
	settings.ShutdownTimeout = 10 * time.Second
	if settings.GapTimeout == 0 {
		settings.GapTimeout = 5 * time.Minute
	}
	created, err := pipeline.New(settings)
	if err != nil {
		t.Fatal(err)
	}

	return created
}

// run starts a pipeline inside the test, and stops it when the test ends.
func (p *pipelineTest) run(t *testing.T, store *sql.DB, settings pipeline.Config) *pipeline.Pipeline {
	t.Helper()

	running := p.pipeline(t, store, settings)
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- running.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-stopped; err != nil {
			t.Errorf("stopping the pipeline: %v", err)
		}
	})

	return running
}

type process struct {
	command *exec.Cmd
	output  *bytes.Buffer
}

func (p *pipelineTest) command(t *testing.T, arguments ...string) *exec.Cmd {
	t.Helper()

	path, err := binary()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(path, arguments...)
	command.Dir = t.TempDir()
	command.Env = append(os.Environ(),
		"APP_ENV=testing",
		"DATABASE_URL="+p.storeURL,
		"SUKI_DATABASE_URL="+config.From(p.client.Context()).Database.Connections["suki"].URL,
	)

	return command
}

// start runs the real pipeline command in a process that a test can kill.
func (p *pipelineTest) start(t *testing.T, flags ...string) *process {
	t.Helper()

	started := &process{command: p.command(t, append([]string{"pipeline:run"}, flags...)...), output: &bytes.Buffer{}}
	started.command.Stdout, started.command.Stderr = started.output, started.output
	if err := started.command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if started.command.ProcessState == nil {
			started.command.Process.Kill()
			started.command.Wait()
		}
		if t.Failed() {
			t.Logf("the pipeline printed:\n%s", started.output)
		}
	})

	return started
}

func (p *process) kill(t *testing.T) {
	t.Helper()

	if err := p.command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	p.command.Wait()
}

func (p *process) stop(t *testing.T) {
	t.Helper()

	if err := p.command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	p.wait(t)
}

func (p *process) wait(t *testing.T) {
	t.Helper()

	p.command.Wait()
	if !strings.Contains(p.output.String(), "The pipeline stopped.") || strings.Contains(p.output.String(), "unsaved") {
		t.Errorf("the pipeline didn't stop cleanly:\n%s", p.output)
	}
}

// loadLedger adds movements to the ledger, with rolled-back ones between them.
func (p *pipelineTest) loadLedger(t *testing.T, count int) {
	t.Helper()

	p.load(t, loadgen.Options{Rate: count, Duration: time.Second, Writers: 10, RollbackShare: 0.05})
}

// lock stops writes to a table in PostgreSQL until the test releases it.
func (p *pipelineTest) lock(t *testing.T, table string) (release func()) {
	t.Helper()

	tx, err := p.store.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(t.Context(), "lock table "+table+" in share row exclusive mode"); err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(func() { tx.Rollback() })
	t.Cleanup(release)

	return release
}

// blocked reports whether a statement is waiting for a lock.
func (p *pipelineTest) blocked() bool {
	var waiting int
	err := p.store.QueryRow("select count(*) from pg_stat_activity where datname = $1 and wait_event_type = 'Lock'", p.database).Scan(&waiting)

	return err == nil && waiting > 0
}

func (p *pipelineTest) stored(t *testing.T, table string) int {
	t.Helper()

	var rows int
	if err := p.store.QueryRowContext(t.Context(), "select count(*) from "+table).Scan(&rows); err != nil {
		t.Fatal(err)
	}

	return rows
}

func (p *pipelineTest) isCopied(t *testing.T) bool {
	t.Helper()

	return p.stored(t, "movements") == p.count(t, "stock_movements")
}

func (p *pipelineTest) waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()

	for deadline := time.Now().Add(30 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting until %s", what)
		}
	}
}

// assertCopied compares every movement, column by column, and the totals with
// sums that MySQL works out from the ledger.
func (p *pipelineTest) assertCopied(t *testing.T) {
	t.Helper()

	want := readMovements(t, p.admin, "select id, product_id, warehouse_id, qty, type, coalesce(reference_type, ''), coalesce(reference_id, 0), created_at from "+p.database+".stock_movements order by id")
	got := readMovements(t, p.store, "select id, product_id, warehouse_id, quantity, type, coalesce(reference_type, ''), coalesce(reference_id, 0), created_at from movements order by id")
	if len(want) == 0 {
		t.Fatal("the ledger is empty, so there is nothing to compare")
	}
	if !slices.Equal(got, want) {
		t.Errorf("the store has %d movements and the ledger %d, or their contents differ", len(got), len(want))
	}

	for name, queries := range map[string][2]string{
		"stock positions": {
			"select concat_ws(' ', product_id, warehouse_id, sum(qty)) from " + p.database + ".stock_movements group by product_id, warehouse_id",
			"select concat_ws(' ', product_id, warehouse_id, on_hand) from stock_positions",
		},
		"minute totals": {
			"select concat_ws(' ', warehouse_id, minute, type, count(*), sum(greatest(qty, 0)), sum(greatest(-qty, 0))) from (select *, date_format(created_at, '%Y-%m-%d %H:%i') as minute from " + p.database + ".stock_movements) as ledger group by warehouse_id, minute, type",
			"select concat_ws(' ', warehouse_id, to_char(minute at time zone 'UTC', 'YYYY-MM-DD HH24:MI'), type, movement_count, units_in, units_out) from minute_totals",
		},
	} {
		want, got := readLines(t, p.admin, queries[0]), readLines(t, p.store, queries[1])
		if !slices.Equal(got, want) {
			t.Errorf("the %s don't match the ledger: there are %d, want %d, or their sums differ", name, len(got), len(want))
		}
	}
}

func readLines(t *testing.T, from *sql.DB, query string) []string {
	t.Helper()

	rows, err := from.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(lines)

	return lines
}

type copiedMovement struct {
	id, product, warehouse, quantity int64
	kind, referenceType              string
	referenceID, createdAt           int64
}

func readMovements(t *testing.T, from *sql.DB, query string) []copiedMovement {
	t.Helper()

	rows, err := from.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var movements []copiedMovement
	for rows.Next() {
		var m copiedMovement
		var createdAt time.Time
		if err := rows.Scan(&m.id, &m.product, &m.warehouse, &m.quantity, &m.kind, &m.referenceType, &m.referenceID, &createdAt); err != nil {
			t.Fatal(err)
		}
		m.createdAt = createdAt.Unix()
		movements = append(movements, m)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	return movements
}

// proxy stands between a pipeline and PostgreSQL, so a test can cut the
// connection without stopping the server for everyone.
type proxy struct {
	url, address, target string

	mu          sync.Mutex
	listener    net.Listener
	connections []net.Conn
}

func newProxy(t *testing.T, storeURL string) *proxy {
	t.Helper()

	address, err := url.Parse(storeURL)
	if err != nil {
		t.Fatal(err)
	}
	target := address.Host
	if address.Port() == "" {
		target = net.JoinHostPort(address.Hostname(), "5432")
	}

	p := &proxy{target: target, address: "127.0.0.1:0"}
	p.listen(t)
	p.address = p.listener.Addr().String()
	address.Host = p.address
	p.url = address.String()
	t.Cleanup(p.stop)

	return p
}

func (p *proxy) listen(t *testing.T) {
	t.Helper()

	listener, err := net.Listen("tcp", p.address)
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.listener = listener
	p.mu.Unlock()

	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", p.target)
			if err != nil {
				client.Close()

				continue
			}
			p.mu.Lock()
			p.connections = append(p.connections, client, server)
			p.mu.Unlock()
			go func() { io.Copy(server, client); server.Close() }()
			go func() { io.Copy(client, server); client.Close() }()
		}
	}()
}

func (p *proxy) stop() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.listener.Close()
	for _, connection := range p.connections {
		connection.Close()
	}
	p.connections = nil
}
