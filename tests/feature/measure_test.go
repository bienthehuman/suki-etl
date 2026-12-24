package feature_test

import (
	"regexp"
	"strings"
	"testing"
)

func TestTheLoadTestAccountsForEveryMovementAndCleansUp(t *testing.T) {
	test := newPipelineTest(t)

	// A busy test machine may miss a target, which only changes the exit code...
	output, _ := test.command(t, "pipeline:measure", "--rate=500", "--duration=3s").CombinedOutput()

	found := regexp.MustCompile(`\| Stored movements \| (\d+) of (\d+) \| all, 0 differences \| met \|`).FindStringSubmatch(string(output))
	if found == nil || found[1] != found[2] || found[1] == "0" {
		t.Errorf("the load test didn't account for every movement:\n%s", output)
	}
	for _, measure := range []string{"Commit to stored, p95", "Backlog cleared after the load", "Peak pipeline memory"} {
		if !strings.Contains(string(output), "| "+measure+" |") {
			t.Errorf("the load test didn't report %q:\n%s", measure, output)
		}
	}

	var stores, ledgers int
	if err := test.store.QueryRowContext(t.Context(), `select count(*) from pg_database where datname like 'agos\_load\_%'`).Scan(&stores); err != nil {
		t.Fatal(err)
	}
	if err := test.admin.QueryRowContext(t.Context(), `select (select count(*) from information_schema.schemata where schema_name like 'agos\_load\_%') + (select count(*) from mysql.user where user like 'agos\_load\_%')`).Scan(&ledgers); err != nil {
		t.Fatal(err)
	}
	if stores+ledgers != 0 {
		t.Errorf("the load test left %d databases in PostgreSQL and %d databases or logins in MySQL", stores, ledgers)
	}
}
