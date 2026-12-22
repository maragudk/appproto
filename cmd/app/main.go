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

	"app/html"
	"app/http"
	"app/jobs"
	"app/port"
	"app/service"
	"app/sqlite"
)

func main() {
	app.Start(start)
}

func start(ctx context.Context, log *slog.Logger, eg app.Goer) error {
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
		appPort, err := port.Local("app")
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

	svc := service.NewFat(service.NewFatOptions{
		Log: log.With("component", "service.Fat"),
	})
	service.Setup(svc, db)

	store, err := sqlitestore.New(ctx, db.H.DB.DB)
	if err != nil {
		return errors.Wrap(err, "error creating sqlite session store")
	}

	server := gluehttp.NewServer(gluehttp.NewServerOptions{
		Address:            address,
		BaseURL:            baseURL,
		CSP:                http.CSP(env.GetBoolOrDefault("CSP_ALLOW_UNSAFE_INLINE", false), env.GetBoolOrDefault("CSP_ALLOW_UNSAFE_EVAL", false)),
		HTMLPage:           html.Page,
		HTTPRouterInjector: http.InjectHTTPRouter(log, svc),
		Log:                log.With("component", "http.Server"),
		PermissionsGetter:  db,
		SecureCookie:       env.GetBoolOrDefault("SECURE_COOKIE", true),
		SessionStore:       store,
		UserActiveChecker:  db,
	})

	eg.Go(func() error {
		return server.Start(ctx)
	})

	eg.Go(func() error {
		runner.Start(ctx)
		return nil
	})

	return nil
}
