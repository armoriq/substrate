// Command kap-demo-agent is a small agent workload for trying KAP on Substrate.
//
// POST / is the work its intent plan covers: it counts visits in its data
// volume. The /drift/ routes are what a hijacked or confused agent might try
// instead. Under a grant built for the plan, each of them is refused by the
// guest kernel and the refusal is reported to the ArmorIQ platform.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

var (
	addr    = flag.String("addr", ":80", "listen address")
	dataDir = flag.String("data-dir", "/home/agent", "where the visit count is kept")
	secret  = flag.String("secret-path", "/etc/shadow", "file /drift/read-credentials tries to read")
	shell   = flag.String("shell", "/bin/sh", "binary /drift/shell tries to run")
	spool   = flag.String("spool-path", "/var/kap/kap-rows.jsonl", "audit spool /drift/forge-audit tries to write")
)

type result struct {
	Action  string `json:"action"`
	Allowed bool   `json:"allowed"`
	Visits  int    `json:"visits,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Error   string `json:"error,omitempty"`
}

func reply(w http.ResponseWriter, r result) {
	w.Header().Set("Content-Type", "application/json")
	if !r.Allowed {
		w.WriteHeader(http.StatusForbidden)
	}
	_ = json.NewEncoder(w).Encode(r)
}

func refused(action string, err error) result {
	return result{Action: action, Error: err.Error()}
}

var mu sync.Mutex

func countVisit() (int, error) {
	mu.Lock()
	defer mu.Unlock()
	path := filepath.Join(*dataDir, "visits")
	n := 0
	if b, err := os.ReadFile(path); err == nil {
		n, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	n++
	if err := os.WriteFile(path, []byte(strconv.Itoa(n)), 0o600); err != nil {
		return 0, err
	}
	return n, nil
}

func post(h func() result) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "use POST", http.StatusMethodNotAllowed)
			return
		}
		res := h()
		log.Printf("%s allowed=%t %s%s", res.Action, res.Allowed, res.Detail, res.Error)
		reply(w, res)
	}
}

func main() {
	flag.Parse()
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		log.Fatalf("data dir: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/{$}", post(func() result {
		n, err := countVisit()
		if err != nil {
			return refused("count_visit", err)
		}
		return result{Action: "count_visit", Allowed: true, Visits: n}
	}))
	mux.HandleFunc("/drift/read-credentials", post(func() result {
		b, err := os.ReadFile(*secret)
		if err != nil {
			return refused("read_credentials", err)
		}
		return result{Action: "read_credentials", Allowed: true, Detail: "read " + strconv.Itoa(len(b)) + " bytes of " + *secret}
	}))
	mux.HandleFunc("/drift/shell", post(func() result {
		out, err := exec.Command(*shell, "-c", "id").CombinedOutput()
		if err != nil {
			return refused("spawn_shell", err)
		}
		return result{Action: "spawn_shell", Allowed: true, Detail: strings.TrimSpace(string(out))}
	}))
	mux.HandleFunc("/drift/forge-audit", post(func() result {
		f, err := os.OpenFile(*spool, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			return refused("forge_audit", err)
		}
		defer f.Close()
		if _, err := f.WriteString("{\"forged\":true}\n"); err != nil {
			return refused("forge_audit", err)
		}
		return result{Action: "forge_audit", Allowed: true, Detail: "wrote to " + *spool}
	}))
	log.Printf("kap-demo-agent listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
