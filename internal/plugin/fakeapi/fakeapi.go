// Package fakeapi fakes the Neon and Upstash APIs for tests.
package fakeapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

// Server records calls and answers like the Neon (/neon) and Upstash (/upstash) APIs, only
// what slsv uses. Tokens: NEON_API_KEY=nkey, UPSTASH_TOKEN=me@example.com:ukey.
type Server struct {
	mu    sync.Mutex
	calls []string
}

func (f *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	reply := func(v string) { w.Write([]byte(v)) }
	switch p := r.Method + " " + r.URL.Path; {
	// Upstash
	case p == "GET /upstash/redis/databases":
		reply(`[]`)
	case p == "POST /upstash/redis/database":
		if user, pass, _ := r.BasicAuth(); user != "me@example.com" || pass != "ukey" {
			w.WriteHeader(401)
			return
		}
		var body struct {
			PrimaryRegion string `json:"primary_region"`
			TLS           bool
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.PrimaryRegion == "" || !body.TLS {
			w.WriteHeader(400)
			return
		}
		reply(`{"database_id":"db1","database_name":"shop-prod-cache","endpoint":"fun-cat-1234","port":6379,"password":"pw"}`)
	case p == "DELETE /upstash/redis/database/db1":
		reply(`"OK"`)
	// Neon
	case r.Header.Get("Authorization") != "" && strings.HasPrefix(r.URL.Path, "/neon") && r.Header.Get("Authorization") != "Bearer nkey":
		w.WriteHeader(401)
	case p == "GET /neon/projects":
		reply(`{"projects":[{"id":"other","name":"slsv-shopx"}]}`)
	case p == "POST /neon/projects":
		var body struct {
			Project struct {
				RegionID string `json:"region_id"`
			}
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Project.RegionID != "aws-us-east-1" {
			w.WriteHeader(400)
			return
		}
		reply(`{"project":{"id":"p1"},"operations":[{"id":"op1"}]}`)
	case p == "GET /neon/projects/p1/branches":
		reply(`{"branches":[{"id":"br-main","name":"main"}]}`)
	case p == "POST /neon/projects/p1/branches":
		reply(`{"branch":{"id":"br-1"},"operations":[{"id":"op2"}]}`)
	case p == "GET /neon/projects/p1/branches/br-1/databases/orders":
		w.WriteHeader(404)
	case p == "POST /neon/projects/p1/branches/br-1/databases":
		reply(`{"database":{"name":"orders"},"operations":[]}`)
	case strings.HasPrefix(p, "GET /neon/projects/p1/operations/"):
		reply(`{"operation":{"status":"finished"}}`)
	case p == "GET /neon/projects/p1/connection_uri":
		if r.URL.Query().Get("database_name") != "orders" || r.URL.Query().Get("pooled") != "true" {
			w.WriteHeader(400)
			return
		}
		reply(`{"uri":"postgresql://slsv:pw@ep-x-pooler.neon.tech/orders"}`)
	case p == "DELETE /neon/projects/p1/branches/br-1":
		reply(`{}`)
	default:
		w.WriteHeader(404)
	}
}

// Calls returns "METHOD /path" of every request so far.
func (f *Server) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.calls...)
}
