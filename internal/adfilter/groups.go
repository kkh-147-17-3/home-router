// Package adfilter defines DNS-only presets. Each entry is a dedicated
// advertising host, never an entire messaging, portal or video domain.
package adfilter

import "slices"

type Group struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
}

// See docs/ad-filtering.md for sources and scope.
var Groups = []Group{
	{"kakao", "KakaoTalk · Daum", []string{
		"serv.ds.kakao.com", "display.ad.daum.net", "analytics.ad.daum.net", "cafe-ads-api.daum.net",
	}},
	{"naver", "Naver", []string{
		"gfp.veta.naver.com", "ad-creative.pstatic.net", "naverpa-phinf.pstatic.net", "searchad-phinf.pstatic.net", "tvetamovie.pstatic.net",
	}},
	{"general", "Web and app ads", []string{
		"pagead2.googlesyndication.com", "googleads.g.doubleclick.net", "securepubads.g.doubleclick.net", "ad.doubleclick.net",
	}},
}

func Known(id string) bool {
	return slices.ContainsFunc(Groups, func(g Group) bool { return g.ID == id })
}
