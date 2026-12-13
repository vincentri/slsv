package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCloudflareZoneIsTheLongestMatchingSuffix(t *testing.T) {
	zones := map[string]string{"shop.com": "z-shop", "eu.shop.com": "z-eu"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(403)
			return
		}
		if id, ok := zones[r.URL.Query().Get("name")]; ok {
			fmt.Fprintf(w, `{"success":true,"result":[{"id":%q}]}`, id)
			return
		}
		fmt.Fprint(w, `{"success":true,"result":[]}`)
	}))
	defer srv.Close()
	cloudflareAPI = srv.URL

	for domain, want := range map[string]string{"api.shop.com": "z-shop", "api.eu.shop.com": "z-eu", "shop.com": "z-shop"} {
		if got, err := cloudflareZone(context.Background(), "tok", domain); err != nil || got != want {
			t.Errorf("%s: got %q %v, want %s", domain, got, err, want)
		}
	}
	if _, err := cloudflareZone(context.Background(), "tok", "api.other.com"); err == nil {
		t.Error("a domain outside the token's zones must fail")
	}
}
