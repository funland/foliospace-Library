package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCloudCatalogShortPairingHTTP(t *testing.T) {
	svc, _ := cloudCatalogFixture(t)
	ts := httptest.NewServer(NewWithOptions(svc, nil, Options{APIToken: testCloudCatalogToken, EnableCloudCatalogSync: true}).Routes())
	defer ts.Close()
	a := newCloudCatalogHTTPClient(t, ts.URL, testCloudCatalogToken)
	b := newCloudCatalogHTTPClient(t, ts.URL, testCloudCatalogToken)
	anon := newCloudCatalogHTTPClient(t, ts.URL, "")
	key := syntheticCatalogKey(9)
	headers := map[string]string{testCloudCatalogKey: key}
	issue := testCloudCatalogOne + "/invite"
	info := a.expect(t, http.StatusOK, http.MethodGet, "/api/client/info", "", nil)
	if !strings.Contains(string(info.body), `"cloudCatalogShortPairingV1":true`) {
		t.Fatal("missing capability")
	}
	anon.expect(t, http.StatusUnauthorized, http.MethodPost, issue, "", headers)
	a.expect(t, http.StatusNotFound, http.MethodPost, issue, "", headers)
	fixture := cloudCatalogTestDocument(t, "Invite")
	tag := cloudCatalogTestETag(t, a.expect(t, http.StatusNoContent, http.MethodPut, testCloudCatalogOne, fixture, map[string]string{testCloudCatalogKey: key, "If-None-Match": "*"}))
	a.expect(t, http.StatusNotFound, http.MethodPost, issue, "", map[string]string{testCloudCatalogKey: syntheticCatalogKey(10)})
	a.expect(t, http.StatusUnauthorized, http.MethodPost, issue, "", map[string]string{"Authorization": "", "Cookie": authCookieName + "=" + testCloudCatalogToken, testCloudCatalogKey: key})
	produce := func() string {
		issued := a.expect(t, http.StatusOK, http.MethodPost, issue, "", headers)
		code := decodeCloudCatalogTestJSON[struct{ Code string }](t, issued.body).Code
		if !validCatalogShortCode(code) || issued.header.Get("Cache-Control") != "no-store" || strings.Contains(string(issued.body), key) {
			t.Fatal("invalid issue response")
		}
		return code
	}
	old := produce()
	code := produce()
	input := func(n string) string { b, _ := json.Marshal(map[string]string{"code": n}); return string(b) }
	anon.expect(t, http.StatusUnauthorized, http.MethodPost, cloudCatalogRedeemPath, input(code), nil)
	b.expect(t, http.StatusBadRequest, http.MethodPost, cloudCatalogRedeemPath, `{"code":"１２３４５６"}`, nil)
	b.expect(t, http.StatusBadRequest, http.MethodPost, cloudCatalogRedeemPath+"?x=1", input(code), nil)
	b.expect(t, http.StatusNotFound, http.MethodPost, cloudCatalogRedeemPath, input(old), nil)
	got := b.expect(t, http.StatusOK, http.MethodPost, cloudCatalogRedeemPath, input(code), nil)
	pair := decodeCloudCatalogTestJSON[catalogInvite](t, got.body)
	if pair.ID != strings.TrimPrefix(testCloudCatalogOne, testCloudCatalogURL) || pair.Key != key || got.header.Get("Cache-Control") != "no-store" {
		t.Fatal("invalid redemption")
	}
	b.expect(t, http.StatusNotFound, http.MethodPost, cloudCatalogRedeemPath, input(code), nil)
	assertCloudCatalogTestDocument(t, b.expect(t, http.StatusOK, http.MethodGet, testCloudCatalogOne, "", map[string]string{testCloudCatalogKey: pair.Key}), fixture, tag)
}

func TestCloudCatalogShortPairingExpiryLimitAndConcurrentRedemption(t *testing.T) {
	now := time.Now()
	var b catalogInvites
	code, status := b.issue("id", "owner-secret-fixture", now)
	if status != http.StatusOK {
		t.Fatal(status)
	}
	if _, status := b.redeem(code, now.Add(cloudCatalogInviteTTL)); status != http.StatusNotFound {
		t.Fatal("expired invite redeemed")
	}
	now = now.Add(cloudCatalogInviteTTL)
	code, status = b.issue("id", "owner-secret-fixture", now)
	if status != http.StatusOK {
		t.Fatal(status)
	}
	for n := 1; n < cloudCatalogRedeemBudget; n++ {
		if _, status = b.redeem("not-an-issued-code", now); status != http.StatusNotFound {
			t.Fatal(status)
		}
	}
	if _, status := b.redeem(code, now); status != http.StatusTooManyRequests {
		t.Fatal("budget did not block redemption")
	}
	var c catalogInvites
	active, status := c.issue("id", "owner-secret-fixture", now)
	if status != http.StatusOK {
		t.Fatal(status)
	}
	var wg sync.WaitGroup
	successes := make(chan bool, 10)
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); _, status := c.redeem(active, now); successes <- status == http.StatusOK }()
	}
	wg.Wait()
	close(successes)
	count := 0
	for won := range successes {
		if won {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("got %d successful redemptions", count)
	}
}
