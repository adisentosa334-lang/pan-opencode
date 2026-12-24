package main

import "testing"

func TestEgressPoolRotation(t *testing.T) {
	p, err := newEgressPool("http://a:1 http://b:2 socks5://c:3")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.List()) != 3 {
		t.Fatalf("pool size = %d", len(p.List()))
	}
	if got := p.Active(); got != "http://a:1" {
		t.Fatalf("active = %q", got)
	}
	for i := 0; i < 5; i++ {
		p.Rotate()
	}
	// idx starts 0; 5 rotates -> idx 5 % 3 = 2 -> c:3
	if got := p.Active(); got != "socks5://c:3" {
		t.Fatalf("active after 5 rotates = %q, want socks5://c:3", got)
	}
	if p.Current() == nil {
		t.Fatal("pool client nil")
	}
}

func TestPoolModeSelectedByProxyPoolFlag(t *testing.T) {
	a := defaultAppConfig(Config{Proxy: "direct", ProxyPool: "http://a:1 http://b:2"})
	if a.EgressMode != "pool" {
		t.Fatalf("egressMode = %q, want pool", a.EgressMode)
	}
	if a.ProxyPool == "" {
		t.Error("proxy pool empty in default config")
	}
}

func TestValidatePoolRequiresEntries(t *testing.T) {
	if err := validateAppConfig(AppConfig{EgressMode: "pool"}); err == nil {
		t.Fatal("empty pool must fail validation")
	}
	if err := validateAppConfig(AppConfig{EgressMode: "pool", ProxyPool: "http://a:1"}); err != nil {
		t.Fatalf("valid pool rejected: %v", err)
	}
}

func TestCurrentBlockPoolAware(t *testing.T) {
	s := &Server{}
	p, err := newEgressPool("http://a:1 http://b:2")
	if err != nil {
		t.Fatal(err)
	}
	s.setPool(p)
	if got := s.currentBlock(nil); got != "pool:http://a:1" {
		t.Fatalf("pool block = %q, want pool:http://a:1", got)
	}
	p.Rotate()
	if got := s.currentBlock(nil); got != "pool:http://b:2" {
		t.Fatalf("pool block after rotate = %q, want pool:http://b:2", got)
	}
}
