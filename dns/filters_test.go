package dns

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/miekg/dns"
)

func TestAdFilterIsolation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(file, []byte("0.0.0.0 display.ad.daum.net\nads.example.test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	b := NewBlocker([]string{file}, nil)
	b.SetAdFilters([]string{"kakao", "naver"})
	if err := b.Reload(); err != nil {
		t.Fatal(err)
	}
	for domain, want := range map[string]string{
		"Display.AD.Daum.Net.": "kakao", "serv.ds.kakao.com": "kakao", "x.gfp.veta.naver.com": "naver",
		"ads.example.test": "custom", "kakao.com": "", "login.kakao.com": "", "mail.naver.com": "", "www.naver.com": "", "naver.com": "", "googlevideo.com": "", "pagead2.googlesyndication.com": "", "notserv.ds.kakao.com": "",
	} {
		if got := b.BlockReason(domain); got != want {
			t.Errorf("%s: got %q, want %q", domain, got, want)
		}
	}
	stats := b.Stats()
	if stats.TotalDomains != 10 {
		t.Fatal("duplicate domains", stats)
	}
	b.AddWhitelist("VETA.NAVER.COM.")
	if b.IsBlocked("gfp.veta.naver.com") {
		t.Fatal("parent whitelist ignored")
	}
	b.RemoveWhitelist("veta.naver.com")
	if !b.IsBlocked("gfp.veta.naver.com") {
		t.Fatal("rule not restored")
	}
	b.SetAdFilters([]string{"general"})
	if b.BlockReason("display.ad.daum.net") != "custom" || b.IsBlocked("serv.ds.kakao.com") || b.BlockReason("pagead2.googlesyndication.com") != "general" {
		t.Fatal("filter selection")
	}
}

type filterWriter struct {
	dns.ResponseWriter
	msg *dns.Msg
}

func (w *filterWriter) RemoteAddr() net.Addr        { return &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1)} }
func (w *filterWriter) WriteMsg(msg *dns.Msg) error { w.msg = msg; return nil }

func TestAdFilterAnswersAndHistory(t *testing.T) {
	b := NewBlocker(nil, nil)
	b.SetAdFilters([]string{"naver"})
	logs := NewQueryLog(5)
	s := NewServer("", nil, b, NewCache(10), logs)
	for _, typ := range []uint16{dns.TypeA, dns.TypeAAAA, dns.TypeHTTPS} {
		w := new(filterWriter)
		s.handleQuery(w, new(dns.Msg).SetQuestion("gfp.veta.naver.com.", typ))
		e := logs.Recent(1)[0]
		if !e.Blocked || e.BlockReason != "naver" {
			t.Fatal(e)
		}
		switch typ {
		case dns.TypeA:
			if !w.msg.Answer[0].(*dns.A).A.IsUnspecified() {
				t.Fatal(w.msg)
			}
		case dns.TypeAAAA:
			if !w.msg.Answer[0].(*dns.AAAA).AAAA.IsUnspecified() {
				t.Fatal(w.msg)
			}
		default:
			if w.msg.Rcode != dns.RcodeNameError {
				t.Fatal(w.msg)
			}
		}
	}
}
