package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"time"

	"maragu.dev/env"
	"maragu.dev/errors"
	"maragu.dev/glue/app"
	gluehttp "maragu.dev/glue/http"
	gluejobs "maragu.dev/glue/jobs"
	"maragu.dev/glue/sql"
	"maragu.dev/glue/sqlitestore"

	"app/atproto"
	"app/html"
	"app/http"
	"app/jobs"
	"app/service"
	"app/sqlite"
)

func main() {
	app.Start(start)
}

func start(ctx context.Context, log *slog.Logger, eg app.Goer) error {
	return startOnNetwork(ctx, log, eg, nil)
}

// startOnNetwork is start with another AT Protocol network than the public one, for tests. There is no way to set it
// from outside the program, because the public one comes with protections against server-side request forgery.
func startOnNetwork(ctx context.Context, log *slog.Logger, eg app.Goer, network *atproto.Network) error {
	databaseLog := log.With("component", "sql.Database")

	jobTimeout := env.GetDurationOrDefault("JOB_QUEUE_TIMEOUT", 10*time.Second)

	db := sqlite.NewDatabase(sqlite.NewDatabaseOptions{
		H: sql.NewHelper(sql.NewHelperOptions{
			JobQueue: sql.JobQueueOptions{
				Timeout: jobTimeout,
			},
			Log: databaseLog,
			SQLite: sql.SQLiteOptions{
				Path: env.GetStringOrDefault("DATABASE_PATH", "app.db"),
			},
		}),
		Log: databaseLog,
	})
	if err := db.H.Connect(ctx); err != nil {
		return errors.Wrap(err, "error connecting to database")
	}

	if err := db.H.MigrateUp(ctx); err != nil {
		return errors.Wrap(err, "error migrating database")
	}

	runner := gluejobs.NewRunner(gluejobs.NewRunnerOpts{
		Log:   log.With("component", "jobs.Runner"),
		Queue: db.H.JobsQ,
	})

	defaultAddress := ":8080"
	if env.GetBoolOrDefault("SERVER_ADDRESS_LOCAL", false) {
		appPort, err := port("app")
		if err != nil {
			return err
		}
		defaultAddress = fmt.Sprint(":", appPort)
	}
	address := env.GetStringOrDefault("SERVER_ADDRESS", defaultAddress)
	_, serverPort, _ := net.SplitHostPort(address)
	baseURL := env.GetStringOrDefault("BASE_URL", "http://localhost:"+serverPort)

	jobs.Register(runner, jobs.RegisterOpts{
		Log: log.With("component", "jobs"),
	})

	client, err := atproto.NewClient(atproto.NewClientOptions{
		AppName:    env.GetStringOrDefault("APP_NAME", "app"),
		BaseURL:    baseURL,
		KeyID:      env.GetStringOrDefault("OAUTH_KEY_ID", ""),
		Network:    network,
		PrivateKey: env.GetStringOrDefault("OAUTH_PRIVATE_KEY", ""),
		Store:      db,
	})
	if err != nil {
		return errors.Wrap(err, "error creating OAuth client")
	}

	svc := service.NewFat(service.NewFatOptions{
		Log: log.With("component", "service.Fat"),
	})
	service.Setup(svc, db, client)

	store, err := sqlitestore.New(ctx, db.H.DB.DB)
	if err != nil {
		return errors.Wrap(err, "error creating sqlite session store")
	}

	server := gluehttp.NewServer(gluehttp.NewServerOptions{
		Address:            address,
		BaseURL:            baseURL,
		CSP:                http.CSP(env.GetBoolOrDefault("CSP_ALLOW_UNSAFE_INLINE", false), env.GetBoolOrDefault("CSP_ALLOW_UNSAFE_EVAL", false)),
		HTMLPage:           html.Page,
		HTTPLogoutInjector: http.InjectHTTPLogout(svc, client),
		HTTPRouterInjector: http.InjectHTTPRouter(log, svc, client),
		Log:                log.With("component", "http.Server"),
		PermissionsGetter:  db,
		SecureCookie:       env.GetBoolOrDefault("SECURE_COOKIE", true),
		SessionStore:       store,
		UserActiveChecker:  db,
		// Signing in waits for servers that users pick, and has a page for when they are too slow, which needs time too.
		WriteTimeout: 45 * time.Second,
	})

	eg.Go(func() error {
		return server.Start(ctx)
	})

	eg.Go(func() error {
		runner.Start(ctx)
		return nil
	})

	eg.Go(func() error {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			if err := svc.DeleteStaleOAuth(ctx); err != nil && ctx.Err() == nil {
				log.ErrorContext(ctx, "Error deleting stale OAuth requests and sessions", "error", err)
			}

			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
			}
		}
	})

	return nil
}
