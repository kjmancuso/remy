// Remy keeps recipe boxes: yours, your mother's, your grandmother's.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"remy/internal/store"
	"remy/internal/version"
	"remy/internal/web"
)

func main() {
	log.SetFlags(log.LstdFlags)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func run() error {
	addr := flag.String("addr", env("REMY_ADDR", "localhost:8080"), "address to listen on")
	data := flag.String("data", env("REMY_DATA", "data"), "folder that holds the recipes")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage:\n  remy [flags]                 run the server\n  remy [flags] passwd <email>  set a new password\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	st, err := store.Open(*data)
	if err != nil {
		return err
	}
	switch flag.Arg(0) {
	case "":
	case "passwd":
		return passwd(st, flag.Arg(1))
	default:
		flag.Usage()
		return fmt.Errorf("unknown command %q", flag.Arg(0))
	}

	app := web.New(st)
	srv := &http.Server{Addr: *addr, Handler: app, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go app.RunBackups(ctx)
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		done <- srv.Shutdown(sctx)
	}()
	log.Printf("Remy is at http://%s, keeping recipes in %s (version: %s)", *addr, *data, version.Current)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-done
}

func passwd(st *store.Store, email string) error {
	if email == "" {
		return errors.New("usage: remy passwd <email>")
	}
	fmt.Fprint(os.Stderr, "New password (shown as you type): ")
	pw, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && pw == "" {
		return err
	}
	err = st.SetPassword(email, strings.TrimRight(pw, "\r\n"))
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no account for %s", email)
	}
	if err == nil {
		fmt.Fprintln(os.Stderr, "Password changed.")
	}
	return err
}
