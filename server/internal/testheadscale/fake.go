// Package testheadscale supplies a loopback Headscale management API fixture.
package testheadscale

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"

	"quietdesk/server/internal/headscale"
)

const APIKey = "headscale-test-fixture"

type Fake struct {
	*httptest.Server
	mu       sync.Mutex
	users    map[string]headscale.User
	nodes    map[string]headscale.Node
	keys     map[string]bool
	policy   string
	nextID   int
	writes   int
	failures int
	broken   bool
}

func New() *Fake {
	f := &Fake{users: map[string]headscale.User{}, nodes: map[string]headscale.Node{}, keys: map[string]bool{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

func (f *Fake) id() string { f.nextID++; return strconv.Itoa(f.nextID) }

func (f *Fake) Stats() (users, writes, nodes, keys int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.users), f.writes, len(f.nodes), len(f.keys)
}

func (f *Fake) Policy() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.policy
}

func (f *Fake) FailWrites(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures = n
}

func (f *Fake) Unhealthy(value bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.broken = value
}

func (f *Fake) SetForeignPolicy(value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.policy = value
}

func (f *Fake) AddNode(user, host string, addresses ...string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.id()
	owner := f.users[user]
	f.nodes[id] = headscale.Node{ID: id, Name: host, User: &owner, IPAddresses: addresses}
	return id
}

func send(w http.ResponseWriter, value any) { _ = json.NewEncoder(w).Encode(value) }

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.broken {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if r.URL.Path == "/version" {
		send(w, map[string]string{"version": "v0.29.8"})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+APIKey {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v1/user":
		users := []headscale.User{}
		for _, user := range f.users {
			if name := r.URL.Query().Get("name"); name == "" || name == user.Name {
				users = append(users, user)
			}
		}
		send(w, map[string]any{"users": users})
	case "POST /api/v1/user":
		var user headscale.User
		if json.NewDecoder(r.Body).Decode(&user) != nil || user.Name == "" || f.users[user.Name].ID != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		user.ID = f.id()
		f.users[user.Name] = user
		send(w, map[string]any{"user": user})
	case "GET /api/v1/node":
		nodes := []headscale.Node{}
		for _, node := range f.nodes {
			if user := r.URL.Query().Get("user"); user == "" || user == node.User.Name {
				nodes = append(nodes, node)
			}
		}
		send(w, map[string]any{"nodes": nodes})
	case "POST /api/v1/preauthkey":
		var body struct {
			User string
			headscale.Key
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || !headscale.ValidID(body.User) || body.Reusable || body.Ephemeral {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body.ID = f.id()
		body.Key.Key = "synthetic-auth-key"
		f.keys[body.ID] = true
		send(w, map[string]any{"preAuthKey": body.Key})
	case "DELETE /api/v1/preauthkey":
		delete(f.keys, r.URL.Query().Get("id"))
		send(w, struct{}{})
	case "GET /api/v1/policy":
		if f.policy == "" {
			w.WriteHeader(http.StatusInternalServerError)
			send(w, map[string]any{"code": 2, "message": "loading ACL from database: acl policy not found"})
			return
		}
		now := time.Now()
		send(w, headscale.Policy{Text: f.policy, UpdatedAt: &now})
	case "PUT /api/v1/policy":
		f.writes++
		if f.failures > 0 {
			f.failures--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var body headscale.Policy
		if json.NewDecoder(r.Body).Decode(&body) != nil || !json.Valid([]byte(body.Text)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.policy = body.Text
		now := time.Now()
		send(w, headscale.Policy{Text: f.policy, UpdatedAt: &now})
	default:
		id := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
		if r.Method == http.MethodDelete && headscale.ValidID(id) {
			if r.URL.Path == "/api/v1/node/"+id {
				delete(f.nodes, id)
				send(w, struct{}{})
				return
			}
			if r.URL.Path == "/api/v1/user/"+id {
				for name, user := range f.users {
					if user.ID == id {
						delete(f.users, name)
					}
				}
				send(w, struct{}{})
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}
}
