package auth

import (
	"context"
	"testing"
)

// Публичный клиент (goauth): секрета нет — Basic не отправляется, client_id идёт в теле формы.
func TestExchangePublicClientSendsNoBasicAndClientIDInBody(t *testing.T) {
	p := newIdP(t)
	p.public = true
	p.idToken = p.sign(t, idClaims(p, nil))
	c := p.client()
	c.ClientSecret = ""
	tok, err := c.Exchange(context.Background(), "good-code", "verifier")
	if err != nil || tok.AccessToken != "at" {
		t.Fatalf("exchange: %+v %v", tok, err)
	}
	if p.gotAuth != "" {
		t.Fatalf("публичный клиент отправил Authorization: %q", p.gotAuth)
	}
	if got := p.gotForm.Get("client_id"); got != "omr-web" {
		t.Fatalf("client_id в теле = %q", got)
	}
	if p.gotForm.Get("client_secret") != "" {
		t.Fatal("client_secret не должен попадать в тело")
	}
}

// Конфиденциальный клиент остаётся на Basic; client_id в теле совпадает с Basic-логином, секрета в теле нет.
func TestExchangeConfidentialClientKeepsBasic(t *testing.T) {
	p := newIdP(t)
	p.idToken = p.sign(t, idClaims(p, nil))
	if _, err := p.client().Exchange(context.Background(), "good-code", "verifier"); err != nil {
		t.Fatal(err)
	}
	if p.gotAuth == "" {
		t.Fatal("конфиденциальный клиент должен отправлять Basic")
	}
	if got := p.gotForm.Get("client_id"); got != "omr-web" {
		t.Fatalf("client_id в теле = %q, ожидался omr-web (совпадает с Basic)", got)
	}
	if p.gotForm.Get("client_secret") != "" {
		t.Fatal("секрет не должен дублироваться в теле")
	}
}
