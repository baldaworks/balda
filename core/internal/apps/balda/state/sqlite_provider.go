package state

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/authcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/providers"
	"github.com/baldaworks/balda/core/internal/apps/balda/sshconnections"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	adksession "google.golang.org/adk/v2/session"
	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

type sqliteProvider struct {
	db             *sql.DB
	stopMonitor    func()
	appKV          *sqliteKVStore
	mcpKV          *sqliteKVStore
	runtimeSession *sqliteRuntimeSessionService
	archive        *sqlChatArchiveStore
	session        *sqliteSessionStore
	operations     *sqlRuntimeOperationStore
	jobs           *sqliteScheduledJobStore
	management     *sqlScheduleManagementStore
	aliases        *sqlAliasStore
	webhook        *sqlWebhookAdmissionStore
	webhookRoutes  *sqlWebhookRouteStore
	runs           *sqlScheduleRunStore
	questions      *sqliteQuestionStore
	turnStatus     *sqlTurnStatusStore
	runtime        *sqliteJobStore
	ingress        *sqliteSessionMemoryIngressOutboxStore
	offset         *sqliteOffsetStore
	plugins        *sqlitePluginStore
	users          usercmd.Store
	mcp            *sqlMCPStore
	providers      *sqlProviderManagementStore
	ssh            *sqlSSHConnectionStore
}

var _ Provider = (*sqliteProvider)(nil)

func (p *sqliteProvider) AddCollaborator(ctx context.Context, c authcmd.Collaborator) error {
	if c.UserID == "" {
		return fmt.Errorf("user_id is required")
	}

	_, err := p.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO balda_collaborators (user_id, username, first_name, added_by, added_at)
		VALUES (?, ?, ?, ?, ?)`,
		c.UserID, c.Username, c.FirstName, c.AddedBy, c.AddedAt.Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("add collaborator: %w", err)
	}
	return nil
}

func (p *sqliteProvider) RemoveCollaborator(ctx context.Context, userID string) error {
	if userID == "" {
		return fmt.Errorf("user_id is required")
	}

	_, err := p.db.ExecContext(ctx, `
		DELETE FROM balda_collaborators
		WHERE user_id = ?`,
		userID,
	)
	if err != nil {
		return fmt.Errorf("remove collaborator: %w", err)
	}
	return nil
}

func (p *sqliteProvider) GetCollaborator(ctx context.Context, userID string) (*authcmd.Collaborator, bool, error) {
	var username, firstName, addedBy, addedAt string
	err := p.db.QueryRowContext(ctx, `
		SELECT username, first_name, added_by, added_at
		FROM balda_collaborators
		WHERE user_id = ?`,
		userID,
	).Scan(&username, &firstName, &addedBy, &addedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("get collaborator: %w", err)
	}

	parsedTime, err := time.Parse(time.RFC3339, addedAt)
	if err != nil {
		return nil, false, fmt.Errorf("parse added_at: %w", err)
	}

	return &authcmd.Collaborator{
		UserID:    userID,
		Username:  username,
		FirstName: firstName,
		AddedBy:   addedBy,
		AddedAt:   parsedTime,
	}, true, nil
}

func (p *sqliteProvider) ListCollaborators(ctx context.Context) ([]authcmd.Collaborator, error) {
	rows, err := p.db.QueryContext(ctx, `
		SELECT user_id, username, first_name, added_by, added_at
		FROM balda_collaborators
		ORDER BY added_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list collaborators: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var collaborators []authcmd.Collaborator
	for rows.Next() {
		var c authcmd.Collaborator
		var addedAt string
		if err := rows.Scan(&c.UserID, &c.Username, &c.FirstName, &c.AddedBy, &addedAt); err != nil {
			return nil, fmt.Errorf("scan collaborator: %w", err)
		}
		parsedTime, err := time.Parse(time.RFC3339, addedAt)
		if err != nil {
			return nil, fmt.Errorf("parse added_at: %w", err)
		}
		c.AddedAt = parsedTime
		collaborators = append(collaborators, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate collaborators: %w", err)
	}

	return collaborators, nil
}

// NewSQLiteProvider initializes balda state storage in a SQLite database.
func NewSQLiteProvider(ctx context.Context, path string) (Provider, error) {
	dbPath := strings.TrimSpace(path)
	if dbPath == "" {
		return nil, fmt.Errorf("sqlite path is required")
	}

	db, err := sql.Open("sqlite", sqliteConnectionString(dbPath))
	if err != nil {
		return nil, fmt.Errorf("open balda state sqlite db: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	for _, stmt := range []string{
		"PRAGMA foreign_keys=ON;",
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			// WAL can be unsupported in some environments. Ignore only this one.
			if stmt == "PRAGMA journal_mode=WAL;" {
				continue
			}
			_ = db.Close()
			return nil, fmt.Errorf("apply balda state pragma %q: %w", stmt, err)
		}
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}

	users := newSQLiteUserStore(db)
	var provider = &sqliteProvider{
		db:             db,
		appKV:          &sqliteKVStore{db: db, namespace: NamespaceApp},
		mcpKV:          &sqliteKVStore{db: db, namespace: NamespaceSessionMCP},
		runtimeSession: &sqliteRuntimeSessionService{db: db},
		archive:        &sqlChatArchiveStore{users: newSQLiteUserStore(db)},
		session:        &sqliteSessionStore{db: db},
		operations:     &sqlRuntimeOperationStore{users: users},
		jobs:           &sqliteScheduledJobStore{db: db},
		management:     &sqlScheduleManagementStore{users: newSQLiteUserStore(db)},
		aliases:        &sqlAliasStore{users: newSQLiteUserStore(db)},
		webhook:        &sqlWebhookAdmissionStore{db: db, bind: func(query string) string { return query }, users: newSQLiteUserStore(db)},
		webhookRoutes:  &sqlWebhookRouteStore{users: newSQLiteUserStore(db)},
		runs:           &sqlScheduleRunStore{db: db, bind: func(query string) string { return query }},
		questions:      &sqliteQuestionStore{db: db},
		turnStatus:     &sqlTurnStatusStore{db: db, bind: func(query string) string { return query }},
		runtime:        &sqliteJobStore{db: db},
		ingress:        &sqliteSessionMemoryIngressOutboxStore{db: db},
		offset:         &sqliteOffsetStore{db: db, key: defaultBaldaBotOffsetKey},
		plugins:        &sqlitePluginStore{db: db},
		users:          newSQLiteUserStore(db),
		mcp:            &sqlMCPStore{users: newSQLiteUserStore(db)},
		providers:      newSQLiteProviderManagementStore(db),
		ssh:            &sqlSSHConnectionStore{users: users},
	}
	provider.stopMonitor = monitorSQLitePool(db)
	return provider, nil
}

func sqliteConnectionString(path string) string {
	query := url.Values{"_txlock": {"immediate"}}
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "busy_timeout(5000)")
	if path == ":memory:" {
		return "file::memory:?" + query.Encode()
	}
	path = filepath.ToSlash(path)
	if filepath.IsAbs(path) && !strings.HasPrefix(path, "/") {
		// Keep native Windows drive letters in the URI path, not its authority.
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: query.Encode()}).String()
}

func (p *sqliteProvider) AppKV() KVStore {
	return p.appKV
}

func (p *sqliteProvider) RuntimeSessions() adksession.Service {
	return p.runtimeSession
}

func (p *sqliteProvider) SessionMCPKV() KVStore {
	return p.mcpKV
}

func (p *sqliteProvider) Sessions() SessionStore {
	return p.session
}

func (p *sqliteProvider) RuntimeOperations() RuntimeOperationStore { return p.operations }

func (p *sqliteProvider) ScheduledJobs() ScheduledJobStore {
	return p.jobs
}

func (p *sqliteProvider) ScheduleManagement() ScheduleManagementStore {
	return p.management
}

func (p *sqliteProvider) Aliases() AliasStore { return p.aliases }

func (p *sqliteProvider) WebhookAdmissions() WebhookAdmissionStore { return p.webhook }

func (p *sqliteProvider) WebhookRoutes() WebhookRouteStore { return p.webhookRoutes }

func (p *sqliteProvider) ScheduleRuns() ScheduleRunStore {
	return p.runs
}

func (p *sqliteProvider) Questions() QuestionStore {
	return p.questions
}

func (p *sqliteProvider) TurnStatus() TurnStatusStore { return p.turnStatus }

func (p *sqliteProvider) SessionMemoryIngressOutbox() SessionMemoryIngressOutboxStore {
	return p.ingress
}

func (p *sqliteProvider) Jobs() JobStore {
	return p.runtime
}

func (p *sqliteProvider) PollingOffsetStore() PollingOffsetStore {
	return p.offset
}

// IntegrationPollingOffsetStore retains an independent cursor across mode changes.
func (p *sqliteProvider) IntegrationPollingOffsetStore(id string) PollingOffsetStore {
	return &sqliteOffsetStore{db: p.offset.db, key: "integration:" + id}
}

func (p *sqliteProvider) Collaborators() CollaboratorStore {
	return p
}

func (p *sqliteProvider) Plugins() PluginStore { return p.plugins }

func (p *sqliteProvider) Integrations() IntegrationStore {
	return &sqlIntegrationStore{users: newSQLiteUserStore(p.db)}
}

func (p *sqliteProvider) ProviderManagement() providers.Store { return p.providers }

func (p *sqliteProvider) SSHConnections() sshconnections.Store {
	return p.ssh
}

func (p *sqliteProvider) MCP() MCPStore { return p.mcp }

func (p *sqliteProvider) Users() usercmd.Store { return p.users }

func (p *sqliteProvider) Close() error {
	if p.stopMonitor != nil {
		p.stopMonitor()
	}
	return p.db.Close()
}

func (p *sqliteProvider) HookManagement() HookManagementStore {
	return &sqlHookManagementStore{users: newSQLiteUserStore(p.db)}
}

func (p *sqliteProvider) MemoryManagement() MemoryManagementStore {
	return &sqlMemoryManagementStore{users: newSQLiteUserStore(p.db)}
}

func (p *sqliteProvider) PluginManagement() PluginManagementStore {
	return &sqlPluginManagementStore{users: newSQLiteUserStore(p.db)}
}

func (p *sqliteProvider) SkillManagement() SkillManagementStore {
	return &sqlSkillManagementStore{users: newSQLiteUserStore(p.db)}
}

func (p *sqliteProvider) ChatArchive() ChatArchiveStore { return p.archive }

func (p *sqliteProvider) SnapshotPins() SnapshotPinStore { return p.operations }
