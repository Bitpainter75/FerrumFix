package main

import "strings"

// videoHosts sind Rechner, deren Links immer ein Video meinen. Ist yt-dlp eingerichtet, gehen sie gleich
// dorthin: Dienste wie Real-Debrid führen manche davon in ihrer Liste, liefern sie aber nicht mehr, und
// viele Mediatheken haben Adressen auf .html, die sonst als Datei gälten. Unterdomains zählen mit. Andere
// Seiten erkennt download weiter daran, dass statt einer Datei eine Webseite kommt.
var videoHosts = []string{
	"youtube.com", "youtu.be", "youtube-nocookie.com", "vimeo.com", "dailymotion.com", "dai.ly", "twitch.tv",
	"ardmediathek.de", "daserste.de", "ardaudiothek.de", "zdf.de", "3sat.de", "arte.tv", "phoenix.de", "kika.de", "funk.net",
	"ndr.de", "wdr.de", "wdrmaus.de", "mdr.de", "rbb-online.de", "sr-mediathek.de", "swrfernsehen.de",
	"hr-fernsehen.de", "hessenschau.de", "sportschau.de", "tagesschau.de", "ardalpha.de",
	"on.orf.at", "tvthek.orf.at", "srf.ch", "rts.ch", "rsi.ch", "playsuisse.ch",
}

// isVideoHost sagt, ob ein Link zu einem bekannten Videoportal oder einer Mediathek führt.
func isVideoHost(link string) bool { return hostIn(link, videoHosts) }

// hostIn sagt, ob der Rechner eines Links in der Liste steht, auch als Unterdomain.
func hostIn(link string, list []string) bool {
	host := hostOf(link)
	for _, v := range list {
		if host == v || strings.HasSuffix(host, "."+v) {
			return true
		}
	}
	return false
}

// isVideoPage ist isVideoHost ohne Links, die selbst auf eine Datei zeigen (etwa eine MP4 oder ein PDF
// vom Server einer Mediathek): die lädt FerrumFix direkt.
func isVideoPage(link string) bool {
	return isVideoHost(link) && !isFileLink(link)
}

// isFileLink sagt, ob die Adresse auf eine gewöhnliche Datei endet.
func isFileLink(link string) bool {
	n := strings.ToLower(nameFromURL(link))
	for _, ext := range []string{".mp4", ".m4v", ".webm", ".mkv", ".mov", ".mp3", ".m4a", ".pdf", ".zip", ".jpg", ".jpeg", ".png", ".webp", ".srt", ".vtt"} {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return false
}
