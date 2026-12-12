// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package hookapp is the part of the GitHub API the edge uses: the App's webhook delivery list and redelivery,
// authenticated with the App's own JWT (not an installation token). It is the hooks subset of loop-worker's
// ghclient, without the request budget, memo, retries or secret scanner, none of which the edge uses.
package hookapp

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Delivery is one entry of the App's webhook delivery list.
type Delivery struct {
	ID          int64     `json:"id"`
	GUID        string    `json:"guid"`
	DeliveredAt time.Time `json:"delivered_at"`
	Redelivery  bool      `json:"redelivery"`
	Status      string    `json:"status"`
	StatusCode  int       `json:"status_code"`
	Event       string    `json:"event"`
	Action      string    `json:"action"`
}

// Failed reports a delivery the receiver did not answer with a 2xx.
func (d Delivery) Failed() bool { return d.StatusCode < 200 || d.StatusCode > 299 }

// Client calls the App endpoints. The key stays in memory; no error carries it.
type Client struct {
	AppID   string
	BaseURL string       // default https://api.github.com
	HTTP    *http.Client // default: 30 s timeout
	Now     func() time.Time
	key     *rsa.PrivateKey
}

// New parses the App's PEM private key (PKCS#1 or PKCS#8 RSA).
func New(appID string, keyPEM []byte) (*Client, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("hookapp: app private key is not PEM")
	}
	k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		pk, perr := x509.ParsePKCS8PrivateKey(block.Bytes)
		rk, ok := pk.(*rsa.PrivateKey)
		if perr != nil || !ok {
			return nil, errors.New("hookapp: app private key is not an RSA key")
		}
		k = rk
	}
	return &Client{AppID: appID, key: k}, nil
}

// signJWT builds an RS256 JWT: iss = app id, iat = now-60s, exp = now+9m.
func (c *Client) signJWT(now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iss": c.AppID, "iat": now.Add(-60 * time.Second).Unix(), "exp": now.Add(9 * time.Minute).Unix()})
	signing := enc.EncodeToString(head) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

func (c *Client) call(ctx context.Context, method, path string) (int, []byte, error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	jwt, err := c.signJWT(now())
	if err != nil {
		return 0, nil, errors.New("hookapp: cannot sign app JWT")
	}
	base, httpc := c.BaseURL, c.HTTP
	if base == "" {
		base = "https://api.github.com"
	}
	if httpc == nil {
		httpc = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, nil)
	if err != nil {
		return 0, nil, errors.New("hookapp: bad request")
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "tbhbdev-events")
	resp, err := httpc.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s %s: request failed", method, path) // the cause can name the URL, never the headers; keep neither
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	return resp.StatusCode, body, err
}

// ListHookDeliveries is GET /app/hook/deliveries: the App's most recent deliveries, newest first.
func (c *Client) ListHookDeliveries(ctx context.Context) ([]Delivery, error) {
	status, body, err := c.call(ctx, "GET", "/app/hook/deliveries?per_page=100")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("GitHub %d: list hook deliveries", status)
	}
	var out []Delivery
	if json.Unmarshal(body, &out) != nil {
		return nil, errors.New("hookapp: bad hook deliveries response")
	}
	return out, nil
}

// RedeliverHook is POST /app/hook/deliveries/{id}/attempts.
func (c *Client) RedeliverHook(ctx context.Context, id int64) error {
	status, _, err := c.call(ctx, "POST", "/app/hook/deliveries/"+strconv.FormatInt(id, 10)+"/attempts")
	if err != nil {
		return err
	}
	if status != http.StatusAccepted && status != http.StatusOK {
		return fmt.Errorf("GitHub %d: redeliver", status)
	}
	return nil
}
