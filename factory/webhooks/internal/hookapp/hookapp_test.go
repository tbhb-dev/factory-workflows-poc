// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package hookapp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeliveriesUseAppJWT(t *testing.T) {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	var hits, auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.Method+" "+r.URL.RequestURI())
		auths = append(auths, r.Header.Get("Authorization"))
		if r.Method == "GET" {
			w.Write([]byte(`[{"id":9,"guid":"g","status":"Invalid HTTP Response: 502","status_code":502,"event":"push"}]`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	c, err := New("42", pemKey)
	if err != nil {
		t.Fatal(err)
	}
	c.BaseURL = srv.URL
	ds, err := c.ListHookDeliveries(context.Background())
	if err != nil || len(ds) != 1 || ds[0].ID != 9 || !ds[0].Failed() {
		t.Fatalf("ds=%v err=%v", ds, err)
	}
	if err := c.RedeliverHook(context.Background(), 9); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(hits, ","); got != "GET /app/hook/deliveries?per_page=100,POST /app/hook/deliveries/9/attempts" {
		t.Fatalf("hits %s", got)
	}
	for _, a := range auths {
		if strings.Count(a, ".") != 2 { // Bearer <jwt>: header.claims.signature
			t.Fatalf("not a JWT: %q", a)
		}
	}
}
