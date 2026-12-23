package migrations

import "embed"

//go:embed [0-9][0-9][0-9]_*.sql
var Files embed.FS

//go:embed agent_grants.sql
var AgentGrants string
