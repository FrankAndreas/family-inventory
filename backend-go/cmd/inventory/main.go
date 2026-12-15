// Command inventory is the family inventory backend: serve (default; --port for another port than 8000, as uvicorn's),
// healthcheck, openapi, backup <path|-> (a consistent copy of the database, for the update script).
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // the family's time zone, also where the system has none

	"github.com/frankandreas/family-hub/go/hub"
	"github.com/frankandreas/family-hub/go/pictures"

	"github.com/frankandreas/family-inventory/backend/internal/api"
	"github.com/frankandreas/family-inventory/backend/internal/auth"
	"github.com/frankandreas/family-inventory/backend/internal/bin"
	"github.com/frankandreas/family-inventory/backend/internal/db"
	"github.com/frankandreas/family-inventory/backend/internal/people"
)

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(os.Args[2:])
	case "healthcheck":
		err = healthcheck()
	case "openapi":
		err = openapi()
	case "backup":
		err = backup(os.Args[2:], os.Stdout)
	default:
		err = fmt.Errorf("unknown command %q (serve, healthcheck, openapi, backup)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "inventory:", err)
		os.Exit(1)
	}
}

func serve(args []string) error {
	addr, err := serveAddr(args)
	if err != nil {
		return err
	}
	if err := pictures.Start(); err != nil {
		return err
	}
	conn, err := db.Open(databaseURL())
	if err != nil {
		return err
	}
	defer conn.Close() // for a start that fails; app.serve closes it itself
	// Before the start: its purge runs in the background, and nobody would wait for it if the port were taken
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer listener.Close() // for a start that fails, as above
	purger := bin.NewPurger(conn)
	if err := start(conn, purger); err != nil {
		return err
	}
	client := &hub.Client{DefaultAppKey: "inventory"}
	slog.Info("Family hub", "url", client.HubURL(), "logins", client.PublicURL(), "app_key", client.AppKey())
	logins := auth.New(conn, client, nil)
	a := &app{
		conn: conn, purger: purger, people: logins.People,
		handler: api.New(api.Deps{DB: conn, Hub: client, Auth: logins, Purger: purger}),
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return a.serve(ctx, listener, stopWithin)
}

// start readies the database: its schema, and the bin's first purge, which the start doesn't wait for.
func start(conn *sql.DB, purger *bin.Purger) error {
	if err := db.Setup(conn); err != nil {
		return err
	}
	purger.IfDue(context.Background(), db.Time{Time: time.Now()})
	return nil
}

// stopWithin is how long stopping may take in all: Docker kills the app 10 seconds after the stop signal.
const stopWithin = 8 * time.Second

// app is the running app: the handler, and what works beside its requests.
type app struct {
	conn    *sql.DB
	purger  *bin.Purger
	people  *people.People
	handler http.Handler
}

// serve answers the listener's requests until ctx ends. Then it takes no more, lets those running and the work beside
// them finish, all together within grace, and closes the database last.
func (a *app) serve(ctx context.Context, listener net.Listener, grace time.Duration) error {
	srv := &http.Server{Handler: a.handler, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	var failed error
	select {
	case failed = <-served:
	case <-ctx.Done():
	}
	stopping, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := srv.Shutdown(stopping); err != nil {
		slog.Warn("Requests were still running at the stop and are cut off", "error", err)
		srv.Close()
	}
	if !a.purger.Wait(stopping) {
		slog.Warn("The purge of the bin was still running at the stop")
	}
	a.people.WaitForRunning(stopping, grace)
	return errors.Join(failed, a.conn.Close())
}

// databaseURL is as the Python backend's database.py: unset means the default, an empty value is taken as it is.
func databaseURL() string {
	url, ok := os.LookupEnv("DATABASE_URL")
	if !ok {
		url = "sqlite:///./data/inventory.db"
	}
	return url
}

// backup writes a consistent copy of the database to the path given, or to out for "-" (the update script's backup).
func backup(args []string, out io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: inventory backup <path|->")
	}
	return db.Backup(databaseURL(), args[0], out)
}

// serveAddr reads serve's options: the port, 8000 unless --port says otherwise (the browser tests run it on another).
func serveAddr(args []string) (string, error) {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := flags.Int("port", 8000, "the port to listen on")
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	if flags.NArg() > 0 {
		return "", fmt.Errorf("serve takes no arguments, only --port")
	}
	if *port < 1 || *port > 65535 {
		return "", fmt.Errorf("--port %d is no port", *port)
	}
	return fmt.Sprintf(":%d", *port), nil
}

// healthcheck exits 0 when the running server answers /health (for the compose healthcheck).
func healthcheck() error {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://localhost:8000/health")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health answered %s", resp.Status)
	}
	return nil
}

// openapi prints the API's OpenAPI document, with every type of the API.
func openapi() error {
	doc, err := api.Document()
	if err != nil {
		return err
	}
	_, err = fmt.Println(string(doc))
	return err
}
