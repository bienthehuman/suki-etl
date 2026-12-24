package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable},
	{Name: "0001_01_01_000001_create_sessions_table", Run: createSessionsTable},
	{Name: "0001_01_01_000002_create_cache_table", Run: createCacheTable},
	{Name: "0001_01_01_000003_create_jobs_table", Run: createJobsTable},
	{Name: "2026_12_23_000001_create_reporting_tables", Run: createReportingTables},
	{Name: "2026_12_23_000002_create_pipeline_tables", Run: createPipelineTables},
	{Name: "2026_12_24_000001_fill_totals_from_movements", Run: fillTotalsFromMovements},
	{Name: "2026_12_25_000001_create_pipeline_health_table", Run: createPipelineHealthTable},
	{Name: "2026_12_25_000002_index_recent_activity", Run: indexRecentActivity},
}
