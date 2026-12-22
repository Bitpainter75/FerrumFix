// Oberfläche von FerrumFix als Web Component <ferrumfix-downloads>. FerrumNix hängt das Element in
// seine Seite /x/ferrumfix/... und setzt:
//   el.ferrumnix  Bausteine des Kerns (get, post, api, confirm, ask, choose, navigate, errorText, lang)
//   el.path       Unterpfad: "" Liste der Pakete, "add" Links hinzufügen, "settings" Einstellungen
// Ohne Shadow DOM, damit Farben und Knöpfe von FerrumNix gelten; eigene Regeln tragen den
// Elementnamen als Präfix.

const T = {
  en: {
    add: 'Add links', settings: 'Settings', pauseAll: 'Pause all', resumeAll: 'Resume all', back: 'Downloads',
    none: 'No downloads running. Add links to start.', noneDone: 'No finished downloads.', clearDone: 'Remove all from the list', clearDoneAsk: 'Remove all {n} finished downloads from the list? The files stay in their folders.', removeEntry: 'Remove from the list', finishedAt: 'finished {date}', loading: 'Loading ...', paused: 'All downloads are paused.',
    summary: '{active} loading, {queued} waiting', speed: '{speed}',
    linksLabel: 'Links', linksHint: 'Paste anything that contains links, one or many, for example from a mail or a web page.', found: '{n} links found',
    name: 'Name of the package', nameHint: 'Empty: taken from the first file', folder: 'Folder', folderHint: 'Subfolder in the download folder, empty: like the name',
    password: 'Password', passwordHint: 'For the links (if the hoster asks) and tried first when extracting', extract: 'Extract archives afterwards', start: 'Start download',
    pause: 'Pause', resume: 'Resume', retry: 'Try again', remove: 'Remove', extractNow: 'Extract', details: 'Files', hide: 'Hide files',
    removeAsk: 'Remove the package {name}?', removeKeep: 'Remove, keep the files', removeDelete: 'Remove and delete the downloaded files', removeHint: 'Extracted files always stay.',
    st: { queued: 'waiting', resolving: 'starting', downloading: 'loading', paused: 'paused', done: 'done', failed: 'failed', solve: 'waits to be solved' },
    solveOpen: 'Solve in the browser', solvePaste: 'Add links', solveApply: 'Use these links', solveCancel: 'Cancel', solveHint: 'Protected link: open it in the browser, solve the captcha, then use the bookmarklet or paste the links shown there.', solveCount: '{n} waiting to be solved',
    solveTitle: 'Links from a protected page', solveFrom: 'Page: {from}', solveFor: 'Use for', solveNew: 'A new package', solveNone: 'No links found on the page.', solveBad: 'The data from the bookmarklet could not be read.', solveSel: '{n} of {total} selected', solveLikely: 'Links of hosters are selected; others stay unselected.',
    bm: 'Protected links', bmHint: 'Pages like keeplinks.org or filecrypt.cc hide the hoster links behind a captcha. Solve it on that page, then click this bookmarklet: it collects the links of the page and brings them here. Drag it into the bookmarks bar of your browser:', bmLink: 'To Downloads', bmManual: 'Without the bookmarklet: copy the links of the solved page and paste them at the waiting link under Active downloads.',
    http403: 'access denied (403)', noService: 'no configured service knows this hoster',
    ex: { waiting: 'waiting to extract', running: 'extracting ...', done: 'extracted', failed: 'extracting failed', password: 'no password fits' },
    via: 'via {name}', viaDirect: 'direct',
    parallel: 'Downloads at the same time', speedLimit: 'Speed limit in KB/s (0: none)', retries: 'Retries after an error',
    extractDefault: 'Extract archives after downloading', deleteArchives: 'Delete the archives after extracting',
    passwords: 'Passwords for archives', passwordsHint: 'One per line. They are tried one after the other when an archive asks for a password.',
    save: 'Save', saved: 'Saved',
    vid: 'Videos (yt-dlp)', vidHint: 'Links to video portals and media libraries that lead to a web page instead of a file are loaded with yt-dlp, if it is in the folder below. FerrumFix never downloads yt-dlp by itself. Picture and sound are always loaded together and joined into MP4 or MKV. For YouTube the sound is also saved as an MP3 next to the video.',
    vidDir: 'Folder: {dir}', vidExpected: 'Expected file: {name} from the official yt-dlp releases on GitHub (also accepted as yt-dlp).', vidFound: 'found: {file}, version {version}', vidMissing: 'not found',
    vidNotExec: 'found: {file}, but not executable', vidMakeExec: 'Allow to run', vidBroken: 'found: {file}, but it does not start (wrong file for this system? Use the musllinux file.)', vidFailed: 'found: {file}, but it reports no version',
    vidFfmpeg: 'ffmpeg', vidFfmpegMissing: 'missing: videos with separate picture and sound cannot be joined', vidDeno: 'Deno (optional)', vidDenoMissing: 'not found: YouTube may be limited. Put deno into the same folder to use it.', vidCheck: 'Check again',
    acc: 'Accounts at hosters', accHint: 'Links are handed to the services in this order. The first one that knows the hoster loads the file; if it fails, the next one tries. Links of other sites are loaded directly. Access data is checked with the service first, stored encrypted by FerrumNix and never shown again.',
    svcNone: 'not set up', svcOk: 'Signed in as {user}', svcPremium: 'premium until {until}', svcPremiumOpen: 'premium', svcFree: 'no premium', svcErr: 'does not work: {err}',
    svcSetup: 'Set up', svcChange: 'Change', svcCancel: 'Cancel', svcToken: 'API key', svcUser: 'User name', svcPassword: 'Password', svcSave: 'Check and save', svcRemove: 'Remove',
    svcRemoveAsk: 'Remove the access to {name}? Its links are then handed to the next service or loaded directly.', svcUp: 'Earlier', svcDown: 'Later',
    svcKind: { bad_token: 'access invalid', unsupported: 'hoster or link not supported', unavailable: 'not available right now', limit: 'traffic or limit reached', premium: 'premium account needed', password: 'password of the link wrong or missing', connect: 'no connection', answer: 'unexpected answer', failed: 'failed' },
    core_unreachable: 'FerrumNix not reachable',
    folderOut: 'Folder: {folder}',
    err: {
      offline: 'file not found (offline)', connect: 'no connection', timeout: 'timeout', interrupted: 'connection lost', incomplete: 'incomplete', bad_range: 'server could not resume',
      blocked_address: 'address not allowed', protected_link: 'protected link (captcha): open it in the browser and add the hoster links shown there', web_page: 'a web page, not a file: the link does not lead straight to a file. For videos put yt-dlp into the folder tools of the plugin data, see Settings',
      video_drm: 'video protected by DRM, cannot be loaded', video_login: 'video needs a sign-in (private or for members only)', video_geo: 'video not available in this country', video_bot: 'the portal asks for a check against bots, try again later', video_js: 'yt-dlp needs a JavaScript runtime here: put deno into the folder tools', video_format: 'no suitable format with picture and sound', video_no_audio: 'only a video without sound was available', video_no_video: 'only sound without a picture was available', video_audio_failed: 'video saved, but the MP3 could not be created', video_failed: 'yt-dlp failed', video_no_file: 'yt-dlp left no file', video_ffmpeg: 'joining picture and sound failed (ffmpeg)', video_tool_missing: 'yt-dlp not found in the folder tools', video_tool_not_executable: 'yt-dlp is not executable, see Settings', video_tool_broken: 'yt-dlp does not start on this system, see Settings', video_tool_old: 'yt-dlp too old, use a current release', tool_missing: 'file not found', tool_chmod_failed: 'could not allow running the file (owner or file system)', bad_url: 'not a valid link', too_many_redirects: 'too many redirects', disk_full: 'disk full', disk_denied: 'no permission to write to the download folder', disk_error: 'the download folder cannot be read or written',
      extract_unsafe: 'archive contains unsafe paths', extract_too_large: 'archive too large when extracted', zip_encrypted: 'encrypted ZIP not supported yet', extract_corrupt: 'archive damaged',
      extract_missing_part: 'a part of the archive is missing', no_links: 'No links found.', too_many_links: 'Too many links.', too_many_packages: 'Too many packages.', bad_settings: 'Invalid settings.',
      bad_password: 'Password too long.', too_many_passwords: 'Too many passwords.',
    },
  },
  de: {
    add: 'Links hinzufügen', settings: 'Einstellungen', pauseAll: 'Alle anhalten', resumeAll: 'Alle fortsetzen', back: 'Downloads',
    none: 'Keine laufenden Downloads. Füge Links hinzu, um zu beginnen.', noneDone: 'Keine abgeschlossenen Downloads.', clearDone: 'Alle aus der Liste entfernen', clearDoneAsk: 'Alle {n} abgeschlossenen Downloads aus der Liste entfernen? Die Dateien bleiben in ihren Ordnern.', removeEntry: 'Aus der Liste entfernen', finishedAt: 'fertig {date}', loading: 'Wird geladen ...', paused: 'Alle Downloads sind angehalten.',
    summary: '{active} laden, {queued} warten', speed: '{speed}',
    linksLabel: 'Links', linksHint: 'Füge beliebigen Text mit Links ein, einen oder viele, etwa aus einer Mail oder von einer Webseite.', found: '{n} Links gefunden',
    name: 'Name des Pakets', nameHint: 'Leer: nach der ersten Datei', folder: 'Ordner', folderHint: 'Unterordner im Download-Ordner, leer: wie der Name',
    password: 'Kennwort', passwordHint: 'Für die Links (falls der Hoster fragt) und beim Entpacken zuerst probiert', extract: 'Archive danach entpacken', start: 'Download starten',
    pause: 'Anhalten', resume: 'Fortsetzen', retry: 'Erneut versuchen', remove: 'Entfernen', extractNow: 'Entpacken', details: 'Dateien', hide: 'Dateien ausblenden',
    removeAsk: 'Paket {name} entfernen?', removeKeep: 'Entfernen, Dateien behalten', removeDelete: 'Entfernen und geladene Dateien löschen', removeHint: 'Entpacktes bleibt immer.',
    st: { queued: 'wartet', resolving: 'startet', downloading: 'lädt', paused: 'angehalten', done: 'fertig', failed: 'fehlgeschlagen', solve: 'wartet auf Lösung' },
    solveOpen: 'Im Browser lösen', solvePaste: 'Links einfügen', solveApply: 'Diese Links übernehmen', solveCancel: 'Abbrechen', solveHint: 'Geschützter Link: im Browser öffnen, das Captcha lösen, dann das Bookmarklet klicken oder die dort gezeigten Links einfügen.', solveCount: '{n} wartet auf Lösung',
    solveTitle: 'Links von einer geschützten Seite', solveFrom: 'Seite: {from}', solveFor: 'Verwenden für', solveNew: 'Ein neues Paket', solveNone: 'Auf der Seite wurden keine Links gefunden.', solveBad: 'Die Angaben des Bookmarklets ließen sich nicht lesen.', solveSel: '{n} von {total} ausgewählt', solveLikely: 'Links zu Hostern sind ausgewählt, andere nicht.',
    bm: 'Geschützte Links', bmHint: 'Seiten wie keeplinks.org oder filecrypt.cc verstecken die Links zu Hostern hinter einem Captcha. Löse es auf der Seite und klicke dann dieses Bookmarklet: Es sammelt die Links der Seite ein und bringt sie hierher. Zieh es in die Lesezeichenleiste deines Browsers:', bmLink: 'An Downloads', bmManual: 'Ohne Bookmarklet: die Links der gelösten Seite kopieren und beim wartenden Link unter Laufende Downloads einfügen.',
    http403: 'Zugriff verweigert (403)', noService: 'kein eingerichteter Dienst kennt diesen Hoster',
    ex: { waiting: 'wartet aufs Entpacken', running: 'wird entpackt ...', done: 'entpackt', failed: 'Entpacken fehlgeschlagen', password: 'kein Kennwort passt' },
    via: 'über {name}', viaDirect: 'direkt',
    parallel: 'Downloads gleichzeitig', speedLimit: 'Geschwindigkeitsgrenze in KB/s (0: keine)', retries: 'Neue Versuche nach einem Fehler',
    extractDefault: 'Archive nach dem Download entpacken', deleteArchives: 'Archive nach dem Entpacken löschen',
    passwords: 'Kennwörter für Archive', passwordsHint: 'Eines je Zeile. Sie werden nacheinander probiert, wenn ein Archiv ein Kennwort verlangt.',
    save: 'Speichern', saved: 'Gespeichert',
    vid: 'Videos (yt-dlp)', vidHint: 'Links zu Videoportalen und Mediatheken, die statt zu einer Datei zu einer Webseite führen, lädt yt-dlp, wenn es im Ordner unten liegt. FerrumFix lädt yt-dlp nie selbst herunter. Bild und Ton werden immer zusammen geladen und zu MP4 oder MKV zusammengeführt. Bei YouTube kommt der Ton zusätzlich als MP3 neben das Video.',
    vidDir: 'Ordner: {dir}', vidExpected: 'Erwartete Datei: {name} aus den offiziellen Releases von yt-dlp auf GitHub (auch als yt-dlp benannt).', vidFound: 'gefunden: {file}, Fassung {version}', vidMissing: 'nicht gefunden',
    vidNotExec: 'gefunden: {file}, aber nicht ausführbar', vidMakeExec: 'Ausführen erlauben', vidBroken: 'gefunden: {file}, startet aber nicht (falsche Datei für dieses System? Die musllinux-Datei nehmen.)', vidFailed: 'gefunden: {file}, meldet aber keine Fassung',
    vidFfmpeg: 'ffmpeg', vidFfmpegMissing: 'fehlt: Videos mit getrenntem Bild und Ton lassen sich nicht zusammenführen', vidDeno: 'Deno (freiwillig)', vidDenoMissing: 'nicht gefunden: YouTube kann eingeschränkt sein. Deno in denselben Ordner legen, um es zu nutzen.', vidCheck: 'Erneut prüfen',
    acc: 'Zugänge zu Hostern', accHint: 'Links gehen in dieser Reihenfolge an die Dienste. Der erste, der den Hoster kennt, lädt die Datei; scheitert er, versucht es der nächste. Links anderer Seiten werden direkt geladen. Zugangsdaten werden zuerst beim Dienst geprüft, von FerrumNix verschlüsselt gespeichert und nie wieder angezeigt.',
    svcNone: 'nicht eingerichtet', svcOk: 'Angemeldet als {user}', svcPremium: 'Premium bis {until}', svcPremiumOpen: 'Premium', svcFree: 'ohne Premium', svcErr: 'funktioniert nicht: {err}',
    svcSetup: 'Einrichten', svcChange: 'Ändern', svcCancel: 'Abbrechen', svcToken: 'API-Schlüssel', svcUser: 'Benutzername', svcPassword: 'Kennwort', svcSave: 'Prüfen und speichern', svcRemove: 'Entfernen',
    svcRemoveAsk: 'Zugang zu {name} entfernen? Seine Links gehen dann an den nächsten Dienst oder werden direkt geladen.', svcUp: 'Früher', svcDown: 'Später',
    svcKind: { bad_token: 'Zugang ungültig', unsupported: 'Hoster oder Link nicht unterstützt', unavailable: 'gerade nicht verfügbar', limit: 'Volumen oder Grenze erreicht', premium: 'Premium-Konto nötig', password: 'Kennwort des Links falsch oder fehlt', connect: 'keine Verbindung', answer: 'unerwartete Antwort', failed: 'fehlgeschlagen' },
    core_unreachable: 'FerrumNix nicht erreichbar',
    folderOut: 'Ordner: {folder}',
    err: {
      offline: 'Datei nicht gefunden (offline)', connect: 'keine Verbindung', timeout: 'Zeitüberschreitung', interrupted: 'Verbindung abgebrochen', incomplete: 'unvollständig', bad_range: 'Server kann nicht fortsetzen',
      blocked_address: 'Adresse nicht erlaubt', protected_link: 'geschützter Link (Captcha): im Browser öffnen und die dort gezeigten Hoster-Links hier einfügen', web_page: 'Webseite statt Datei: der Link führt nicht direkt zu einer Datei. Für Videos yt-dlp in den Ordner tools der Plugin-Daten legen, siehe Einstellungen',
      video_drm: 'Video mit DRM geschützt, lässt sich nicht laden', video_login: 'Video verlangt eine Anmeldung (privat oder nur für Mitglieder)', video_geo: 'Video in diesem Land nicht verfügbar', video_bot: 'das Portal verlangt eine Prüfung gegen Bots, später erneut versuchen', video_js: 'yt-dlp braucht hier eine JavaScript-Laufzeit: deno in den Ordner tools legen', video_format: 'kein passendes Format mit Bild und Ton', video_no_audio: 'es gab nur ein Video ohne Ton', video_no_video: 'es gab nur Ton ohne Bild', video_audio_failed: 'Video gespeichert, aber die MP3 ließ sich nicht erstellen', video_failed: 'yt-dlp fehlgeschlagen', video_no_file: 'yt-dlp hat keine Datei hinterlassen', video_ffmpeg: 'Zusammenführen von Bild und Ton fehlgeschlagen (ffmpeg)', video_tool_missing: 'yt-dlp im Ordner tools nicht gefunden', video_tool_not_executable: 'yt-dlp ist nicht ausführbar, siehe Einstellungen', video_tool_broken: 'yt-dlp startet auf diesem System nicht, siehe Einstellungen', video_tool_old: 'yt-dlp zu alt, eine aktuelle Fassung nehmen', tool_missing: 'Datei nicht gefunden', tool_chmod_failed: 'Ausführen ließ sich nicht erlauben (Besitzer oder Dateisystem)', bad_url: 'kein gültiger Link', too_many_redirects: 'zu viele Weiterleitungen', disk_full: 'Platte voll', disk_denied: 'keine Schreibrechte im Ordner der Downloads', disk_error: 'der Ordner der Downloads lässt sich nicht lesen oder beschreiben',
      extract_unsafe: 'Archiv enthält unsichere Pfade', extract_too_large: 'Archiv entpackt zu groß', zip_encrypted: 'verschlüsselte ZIP noch nicht unterstützt', extract_corrupt: 'Archiv beschädigt',
      extract_missing_part: 'ein Teil des Archivs fehlt', no_links: 'Keine Links gefunden.', too_many_links: 'Zu viele Links.', too_many_packages: 'Zu viele Pakete.', bad_settings: 'Ungültige Einstellungen.',
      bad_password: 'Kennwort zu lang.', too_many_passwords: 'Zu viele Kennwörter.',
    },
  },
}

// Namen und Hinweise der Dienste (wo man den Schlüssel findet); die Liste selbst liefert der Server.
const SERVICES = {
  onefichier: { name: '1fichier', help: '1fichier.com/console/params.pl' },
  rapidgator: { name: 'Rapidgator', help: '' },
  realdebrid: { name: 'Real-Debrid', help: 'real-debrid.com/apitoken' },
  alldebrid: { name: 'AllDebrid', help: 'alldebrid.com/apikeys' },
  premiumize: { name: 'Premiumize.me', help: 'premiumize.me/account' },
  torbox: { name: 'TorBox', help: 'torbox.app/settings' },
  debridlink: { name: 'Debrid-Link', help: 'debrid-link.com/webapp/apikey' },
}

// social: Links zu sozialen Netzwerken und Suchmaschinen, die auf geschützten Seiten stehen, aber
// nie die gesuchten Dateien sind.
const SOCIAL = ['facebook.com', 'twitter.com', 'x.com', 't.me', 'telegram.me', 'reddit.com', 'google.com', 'youtube.com', 'instagram.com', 'pinterest.com', 'whatsapp.com', 'linkedin.com', 'tiktok.com', 'discord.gg', 'discord.com']
const social = (u) => {
  try {
    const h = new URL(u).hostname.replace(/^www\./, '')
    return SOCIAL.some((d) => h === d || h.endsWith('.' + d))
  } catch {
    return false
  }
}

// finished: alle Dateien geladen und nichts mehr zu entpacken (wie isFinished im Server).
const finished = (p) => p.links.length > 0 && p.links.every((l) => l.state === 'done') && !['waiting', 'running', 'failed', 'password'].includes(p.extractState || '')

const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c])
const linkRe = /https?:\/\/[^\s<>"'`]+/g

let locale

function bytes(n) {
  if (!n) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < u.length - 1) {
    n /= 1024
    i++
  }
  return n.toLocaleString(locale, n >= 10 || i === 0 ? { maximumFractionDigits: 0 } : { minimumFractionDigits: 1, maximumFractionDigits: 1 }) + ' ' + u[i]
}

function countLinks(text) {
  const seen = new Set()
  for (let m of String(text).match(linkRe) || []) seen.add(m.replace(/[.,;:!?)\]}]+$/, ''))
  return seen.size
}

class FerrumFixDownloads extends HTMLElement {
  constructor() {
    super()
    this._path = ''
    this.state = null
    this.error = ''
    this.open = new Set() // aufgeklappte Pakete
    this.closed = new Set() // von Hand zugeklappte Pakete mit wartenden Links
    this.form = null // Eingaben auf "add" bzw. "settings"
    this.services = null // Dienste mit Stand der Konten
    this.editSvc = '' // Dienst, dessen Zugang gerade bearbeitet wird
    this.svcError = ''
    this.solving = '' // Link, bei dem das Einfügefeld offen ist
    this.solveText = ''
    this.solveData = null // Angaben des Bookmarklets auf der Seite solve
    this.pendingAdd = '' // Text für die Seite add
    this.timer = null
    this.notice = ''
  }

  get tr() {
    const lang = String(this.ferrumnix?.lang || 'en').split('-')[0]
    return T[lang] || T.en
  }

  t(key, vars = {}) {
    const find = (o) => key.split('.').reduce((x, k) => x?.[k], o)
    let s = find(this.tr) ?? find(T.en) ?? key
    for (const [k, v] of Object.entries(vars)) s = s.replaceAll('{' + k + '}', v)
    return s
  }

  errText(err) {
    const code = typeof err === 'string' ? err : err?.code || err?.data?.error || ''
    const m = /^([a-z0-9]+)_([a-z_]+)$/.exec(code)
    if (m && SERVICES[m[1]] && this.tr.svcKind[m[2]] !== undefined) return SERVICES[m[1]].name + ': ' + this.t('svcKind.' + m[2])
    if (code === 'core_unreachable') return this.t('core_unreachable')
    if (code === 'http_403') return this.t('http403')
    return this.tr.err[code] || T.en.err[code] || (typeof err === 'string' ? err : this.ferrumnix?.errorText?.(err) || String(err?.message || err))
  }

  set path(p) {
    const next = String(p || '').split('?')[0]
    if (next === this._path) return
    this._path = next
    this.form = null
    this.error = ''
    this.notice = this.svcError = this.editSvc = ''
    this.tools = null
    if (this.isConnected) this.load()
  }

  get path() {
    return this._path
  }

  connectedCallback() {
    this.load()
    this.timer = setInterval(() => {
      if (!document.hidden && (this._path === '' || this._path === 'done')) this.load(true)
    }, 2000)
  }

  disconnectedCallback() {
    clearInterval(this.timer)
  }

  async load(quiet = false) {
    if (!this.ferrumnix) return
    try {
      this.state = await this.ferrumnix.get('/state')
      if (!quiet) this.error = ''
    } catch (err) {
      this.error = this.errText(err)
    }
    if (this._path === 'settings' && !this.form && this.state) {
      const s = this.state.settings
      this.form = { ...s, passwords: (s.passwords || []).join('\n') }
    }
    if (this._path === 'hosters' && !this.services) this.loadServices()
    if (this._path === 'settings' && !this.tools && !quiet) this.loadTools()
    if (this._path === 'add' && !this.form) {
      this.form = { text: this.pendingAdd, name: '', folder: '', password: '', extract: this.state?.settings?.extract ?? true }
      this.pendingAdd = ''
    }
    if (this._path === 'solve' && !this.solveData) this.readSolve()
    // Beim Ausfüllen nicht neu zeichnen, sonst ginge die Eingabe verloren.
    if (quiet && this.solving) return
    if (!quiet || this._path === '' || this._path === 'done') this.render()
  }

  // loadTools holt den Stand von yt-dlp, ffmpeg und Deno (Fassung erfragt der Server einmal je Datei).
  async loadTools() {
    this.tools = { loading: true }
    try {
      this.tools = await this.ferrumnix.get('/tools')
    } catch (err) {
      this.tools = { error: this.errText(err) }
    }
    if (this._path === 'settings') this.render()
  }

  toolLine(label, info, missing, name) {
    let st
    if (!info || !info.found) st = `<span class="ffx-warn">${esc(missing)}</span>`
    else if (info.error === 'not_executable') st = `<span class="ffx-err">${esc(this.t('vidNotExec', { file: info.file }))}</span> <button type="button" data-toolexec="${esc(name)}">${esc(this.t('vidMakeExec'))}</button>`
    else if (info.error === 'tool_broken') st = `<span class="ffx-err">${esc(this.t('vidBroken', { file: info.file }))}</span>`
    else if (info.error) st = `<span class="ffx-err">${esc(this.t('vidFailed', { file: info.file }))}</span>`
    else st = `<span>${esc(this.t('vidFound', { file: info.file, version: info.version }))}</span>`
    return `<div class="ffx-small"><strong>${esc(label)}</strong>: ${st}</div>`
  }

  toolsCard() {
    const v = this.tools
    let body
    if (!v || v.loading) body = `<p class="dim">${esc(this.t('loading'))}</p>`
    else if (v.error) body = `<p class="ffx-err">${esc(v.error)}</p>`
    else body = `${this.toolLine('yt-dlp', v.ytdlp, this.t('vidMissing'), 'ytdlp')}
      ${this.toolLine(this.t('vidFfmpeg'), v.ffmpeg, this.t('vidFfmpegMissing'), '')}
      ${this.toolLine(this.t('vidDeno'), v.deno, this.t('vidDenoMissing'), 'deno')}
      <p class="dim ffx-small">${esc(this.t('vidDir', { dir: v.dir }))}<br>${esc(this.t('vidExpected', { name: v.expected }))}</p>`
    return `<div class="card ffx-form" data-tools><h3>${esc(this.t('vid'))}</h3>
      <p class="dim ffx-small">${esc(this.t('vidHint'))}</p>${body}
      <div class="ffx-actions"><button type="button" data-toolcheck>${esc(this.t('vidCheck'))}</button></div></div>`
  }

  bindTools() {
    this.querySelector('[data-toolcheck]')?.addEventListener('click', () => this.loadTools())
    this.querySelectorAll('[data-toolexec]').forEach((b) => b.addEventListener('click', async () => {
      try {
        this.tools = await this.ferrumnix.post('/tools/' + encodeURIComponent(b.dataset.toolexec) + '/executable', {})
        this.error = ''
      } catch (err) {
        this.error = this.errText(err)
      }
      this.render()
    }))
  }

  async loadServices() {
    try {
      this.services = (await this.ferrumnix.get('/services')).services
    } catch (err) {
      this.services = []
      this.svcError = this.errText(err)
    }
    if (this._path === 'hosters') this.render()
  }

  render() {
    locale = this.ferrumnix?.lang || undefined
    if (this._path === 'add') return this.renderAdd()
    if (this._path === 'settings') return this.renderSettings()
    if (this._path === 'hosters') return this.renderHosters()
    if (this._path === 'solve') return this.renderSolve()
    return this.renderList(this._path === 'done')
  }

  head(title) {
    const top = title ? `<div class="ffx-top"><button data-go="">${esc(this.t('back'))}</button><h2>${esc(title)}</h2></div>` : ''
    return `${this.styles()}${top}${this.error ? `<p class="error">${esc(this.error)}</p>` : ''}`
  }

  pkgStats(p) {
    let size = 0, done = 0, speed = 0, failed = 0, active = 0, finished = 0, paused = 0, solve = 0
    for (const l of p.links) {
      size += l.size || 0
      done += l.state === 'done' ? l.size || l.done : l.done
      speed += l.speed || 0
      if (l.state === 'failed') failed++
      if (l.state === 'downloading' || l.state === 'resolving') active++
      if (l.state === 'done') finished++
      if (l.state === 'paused') paused++
      if (l.state === 'solve') solve++
    }
    return { size, done, speed, failed, active, finished, paused, solve, count: p.links.length }
  }

  renderList(done) {
    const st = this.state
    if (!st) {
      this.innerHTML = `${this.styles()}<p class="dim">${esc(this.error || this.t('loading'))}</p>`
      return
    }
    const s = st.settings
    const pk = st.packages.filter((p) => finished(p) === !!done)
    let top
    if (done) {
      top = `<div class="ffx-top"><span class="ffx-grow"></span>
        ${pk.length ? `<button data-act="clearDone">${esc(this.t('clearDone'))}</button>` : ''}</div>`
      pk.sort((a, b) => String(b.finished || '').localeCompare(String(a.finished || '')))
    } else {
      top = `<div class="ffx-top">
      <button class="accent" data-go="add">${esc(this.t('add'))}</button>
      <button data-act="toggleAll">${esc(s.paused ? this.t('resumeAll') : this.t('pauseAll'))}</button>
      <span class="ffx-grow"></span>
      <span class="dim">${esc(this.t('summary', { active: st.active, queued: st.queued }))}${st.speed ? ' · ' + esc(bytes(st.speed)) + '/s' : ''}</span>
    </div>`
      pk.reverse()
    }
    const paused = s.paused && !done ? `<p class="ffx-warn">${esc(this.t('paused'))}</p>` : ''
    const list = pk.length
      ? pk.map((p) => this.renderPackage(p, done)).join('')
      : `<div class="card ffx-empty dim">${esc(this.t(done ? 'noneDone' : 'none'))}</div>`
    this.innerHTML = `${this.styles()}${top}${this.error ? `<p class="error">${esc(this.error)}</p>` : ''}${paused}<div class="ffx-list">${list}</div>`
    this.bind()
    this.querySelector('[data-act="clearDone"]')?.addEventListener('click', () => this.clearDone(pk.length))
  }

  renderPackage(p, done) {
    const x = this.pkgStats(p)
    const pct = x.size > 0 ? Math.min(100, Math.floor((x.done * 100) / x.size)) : x.count ? Math.floor((x.finished * 100) / x.count) : 0
    let state = `${x.finished} / ${x.count}`
    if (x.active) state += ' · ' + this.t('st.downloading') + (x.speed ? ' ' + bytes(x.speed) + '/s' : '')
    if (x.failed) state += ' · ' + x.failed + ' ' + this.t('st.failed')
    if (x.paused) state += ' · ' + this.t('st.paused')
    if (x.solve) state += ' · ' + this.t('solveCount', { n: x.solve })
    if (done && p.finished && !p.finished.startsWith('0001')) state += ' · ' + this.t('finishedAt', { date: new Date(p.finished).toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'short' }) })
    if (p.extractState) state += ' · ' + this.t('ex.' + p.extractState) + (p.extractError && p.extractState === 'failed' ? ' (' + this.errText(p.extractError) + ')' : '')
    const busy = p.links.some((l) => ['queued', 'resolving', 'downloading'].includes(l.state))
    const lvl = (x.failed && !busy) || p.extractState === 'failed' || p.extractState === 'password' ? 'error' : pct >= 100 && !busy ? 'ok' : ''
    const canPause = p.links.some((l) => ['queued', 'resolving', 'downloading'].includes(l.state))
    const canResume = p.links.some((l) => l.state === 'paused')
    const canRetry = x.failed > 0 || p.extractState === 'failed' || p.extractState === 'password'
    const canExtract = !p.extract && x.finished === x.count && x.count > 0
    // Wartet ein Link auf Lösung, steht das Paket offen, damit "Im Browser lösen" gleich zu sehen ist.
    const open = this.open.has(p.id) || (x.solve > 0 && !this.closed.has(p.id))
    const links = open ? `<div class="ffx-links">${p.links.map((l) => this.renderLink(l)).join('')}</div>` : ''
    return `<div class="card ffx-pkg">
      <div class="ffx-head"><span class="ffx-dot ${lvl}"></span><strong class="ffx-name">${esc(p.name)}</strong><span class="dim ffx-small">${esc(this.t('folderOut', { folder: p.folder }))}</span></div>
      <div class="ffx-row"><span class="ffx-bar"><span class="${lvl}" style="width:${pct}%"></span></span><span class="ffx-pct">${pct} %</span></div>
      <div class="ffx-small dim">${esc(state)}${x.size ? ' · ' + esc(bytes(x.done)) + ' / ' + esc(bytes(x.size)) : ''}</div>
      <div class="ffx-actions">
        ${canPause ? `<button data-pkg="${esc(p.id)}" data-act="pause">${esc(this.t('pause'))}</button>` : ''}
        ${canResume ? `<button data-pkg="${esc(p.id)}" data-act="resume">${esc(this.t('resume'))}</button>` : ''}
        ${canRetry ? `<button data-pkg="${esc(p.id)}" data-act="retry">${esc(this.t('retry'))}</button>` : ''}
        ${canExtract ? `<button data-pkg="${esc(p.id)}" data-act="extract">${esc(this.t('extractNow'))}</button>` : ''}
        <button data-pkg="${esc(p.id)}" data-act="details">${esc(open ? this.t('hide') : this.t('details'))}</button>
        <span class="ffx-grow"></span>
        ${done ? `<button data-pkg="${esc(p.id)}" data-act="forget">${esc(this.t('removeEntry'))}</button>` : `<button data-pkg="${esc(p.id)}" data-act="remove">${esc(this.t('remove'))}</button>`}
      </div>${links}
    </div>`
  }

  renderLink(l) {
    const pct = l.size > 0 ? Math.min(100, Math.floor(((l.state === 'done' ? l.size : l.done) * 100) / l.size)) : l.state === 'done' ? 100 : 0
    const bits = [this.t('st.' + l.state)]
    if (l.state === 'downloading' && l.speed) bits.push(bytes(l.speed) + '/s')
    if (l.size) bits.push(bytes(l.state === 'done' ? l.size : l.done) + ' / ' + bytes(l.size))
    if (l.via) bits.push(l.via === 'direct' ? this.t('viaDirect') : this.t('via', { name: l.via === 'video' ? 'yt-dlp' : SERVICES[l.via]?.name || l.via }))
    if (l.error && l.state !== 'solve') {
      let e = this.errText(l.error)
      // Direkt geladen, obwohl Konten eingerichtet sind: dann kannte keiner den Hoster.
      if (l.via === 'direct' && /^http_4/.test(l.error) && this.state?.hasServices) e += ' · ' + this.t('noService')
      bits.push(e)
    }
    if (l.note) bits.push(this.errText(l.note))
    const lvl = l.state === 'failed' ? 'error' : l.state === 'done' ? 'ok' : ''
    const solving = l.state === 'solve' && this.solving === l.id
    return `<div class="ffx-link">
      <div class="ffx-lname" title="${esc(l.url)}">${esc((l.file || l.name || l.url) + (l.audio ? ' + ' + l.audio : ''))}</div>
      <div class="ffx-row"><span class="ffx-bar"><span class="${lvl}" style="width:${pct}%"></span></span><span class="ffx-small dim">${esc(bits.join(' · '))}</span></div>
      <div class="ffx-lact">
        ${l.state === 'solve' ? `<a class="plain ffx-a" href="${esc(l.url)}" target="_blank" rel="noopener noreferrer">${esc(this.t('solveOpen'))}</a>${solving ? '' : `<button class="plain" data-link="${esc(l.id)}" data-act="paste">${esc(this.t('solvePaste'))}</button>`}` : ''}
        ${l.state === 'failed' || l.state === 'paused' ? `<button class="plain" data-link="${esc(l.id)}" data-act="retry">${esc(this.t('retry'))}</button>` : ''}
        <button class="plain" data-link="${esc(l.id)}" data-act="remove">${esc(this.t('remove'))}</button>
      </div>
      ${l.state === 'solve' ? `<div class="ffx-small dim ffx-solvehint">${esc(this.t('solveHint'))} ${this.bookmarkletLink()}</div>` : ''}
      ${solving ? `<form class="ffx-solve" data-solve="${esc(l.id)}">
        <textarea name="text" rows="4" class="ffx-mono" placeholder="https://...">${esc(this.solveText)}</textarea>
        <div class="ffx-actions"><button class="accent" type="submit">${esc(this.t('solveApply'))}</button><button type="button" data-solvecancel>${esc(this.t('solveCancel'))}</button></div>
      </form>` : ''}
    </div>`
  }

  // readSolve liest die Angaben des Bookmarklets aus dem Fragment der Adresse (geht nie an einen
  // Server) und nimmt sie danach aus der Adresse.
  async readSolve() {
    let d = null
    try {
      d = JSON.parse(decodeURIComponent(location.hash.slice(1)))
    } catch {}
    if (location.hash) history.replaceState(history.state, '', location.pathname + location.search)
    if (!d || typeof d.from !== 'string' || !Array.isArray(d.links)) {
      this.solveData = { bad: true, links: [] }
      return this.render()
    }
    const links = [...new Set(d.links.filter((x) => typeof x === 'string' && /^https?:\/\//i.test(x) && x.length <= 4096))].slice(0, 1000)
    this.solveData = { from: d.from.slice(0, 4096), links, svc: [], sel: new Set() }
    try {
      const r = await this.ferrumnix.post('/hosts/check', { links })
      this.solveData.svc = r.services || []
    } catch {}
    // Vorauswahl: Links, die ein eingerichteter Dienst lädt; kennt keiner einen, alle außer Linkschutz.
    const svc = this.solveData.svc
    // Videoportale zählen nicht als Dienst: ein Trailer auf der Seite soll die Links daneben nicht abwählen.
    const loads = (i) => svc[i] && svc[i] !== 'protector' && svc[i] !== 'video'
    const known = links.some((_, i) => loads(i))
    links.forEach((x, i) => {
      if (known ? loads(i) : svc[i] !== 'protector' && !social(x)) this.solveData.sel.add(x)
    })
    this.render()
  }

  renderSolve() {
    const d = this.solveData
    if (!d || !this.state) {
      this.innerHTML = `${this.head('')}<p class="dim">${esc(this.t('loading'))}</p>`
      return
    }
    if (d.bad || !d.links.length) {
      this.innerHTML = `${this.head('')}<div class="card ffx-form"><p>${esc(this.t(d.bad ? 'solveBad' : 'solveNone'))}</p></div>`
      return
    }
    const waiting = []
    for (const p of this.state.packages) for (const l of p.links) if (l.state === 'solve') waiting.push({ p, l })
    const norm = (u) => {
      try {
        const x = new URL(u)
        return x.hostname.replace(/^www\./, '') + x.pathname.replace(/\/+$/, '')
      } catch {
        return u
      }
    }
    if (d.target === undefined) d.target = (waiting.find((w) => norm(w.l.url) === norm(d.from)) || (waiting.length === 1 ? waiting[0] : null))?.l.id || ''
    const opts = waiting.map((w) => `<option value="${esc(w.l.id)}" ${d.target === w.l.id ? 'selected' : ''}>${esc(w.p.name + ': ' + w.l.url)}</option>`).join('')
    const rows = d.links.map((x, i) => {
      const s = d.svc[i]
      const tag = s === 'protector' ? '' : s === 'video' ? 'yt-dlp' : s ? SERVICES[s]?.name || s : this.t('viaDirect')
      return `<label class="ffx-check ffx-pick"><input type="checkbox" data-pick="${i}" ${d.sel.has(x) ? 'checked' : ''}> <span class="ffx-mono ffx-url">${esc(x)}</span>${tag ? `<span class="dim ffx-small">${esc(tag)}</span>` : ''}</label>`
    }).join('')
    this.innerHTML = `${this.head('')}<div class="card ffx-form">
      <h3>${esc(this.t('solveTitle'))}</h3>
      <p class="dim ffx-small ffx-url">${esc(this.t('solveFrom', { from: d.from }))}</p>
      <label>${esc(this.t('solveFor'))}<select data-target><option value="">${esc(this.t('solveNew'))}</option>${opts}</select></label>
      <p class="dim ffx-small">${esc(this.t('solveSel', { n: d.sel.size, total: d.links.length }))}. ${esc(this.t('solveLikely'))}</p>
      <div class="ffx-picks">${rows}</div>
      <div class="ffx-actions"><button class="accent" data-solveuse ${d.sel.size ? '' : 'disabled'}>${esc(this.t('solveApply'))}</button></div>
    </div>`
    this.querySelector('[data-target]').addEventListener('change', (e) => (d.target = e.target.value))
    this.querySelectorAll('[data-pick]').forEach((c) => c.addEventListener('change', () => {
      const x = d.links[Number(c.dataset.pick)]
      if (c.checked) d.sel.add(x)
      else d.sel.delete(x)
      this.render()
    }))
    this.querySelector('[data-solveuse]').addEventListener('click', async () => {
      const text = d.links.filter((x) => d.sel.has(x)).join('\n')
      if (!d.target) {
        this.pendingAdd = text
        this.solveData = null
        return this.ferrumnix.navigate('add')
      }
      try {
        await this.ferrumnix.post('/links/' + encodeURIComponent(d.target) + '/solve', { text })
        this.solveData = null
        this.ferrumnix.navigate('')
      } catch (err) {
        this.error = this.errText(err)
        this.render()
      }
    })
  }

  // bookmarklet sammelt auf einer gelösten Seite die Links zu anderen Rechnern und öffnet damit die
  // Seite solve dieser Installation; die Links stehen im Fragment und gehen nie an einen Server.
  bookmarklet() {
    const target = location.origin + '/x/ferrumfix/solve#'
    return 'javascript:(()=>{const h=location.hostname,s=new Set(),add=x=>{try{const u=new URL(x,location.href);if(/^https?:$/.test(u.protocol)&&u.hostname!==h)s.add(u.href)}catch(e){}};' +
      "document.querySelectorAll('a[href]').forEach(a=>add(a.href));const t=[document.body?document.body.innerText:''];" +
      "document.querySelectorAll('textarea,input').forEach(e=>t.push(e.value||''));" +
      "(t.join(' ').match(/https?:\\/\\/[^\\s<>\"']+/g)||[]).forEach(add);" +
      'window.open(' + JSON.stringify(target) + '+encodeURIComponent(JSON.stringify({from:location.href,links:[...s].slice(0,1000)})),"_blank")})()'
  }

  // bookmarkletCard erklärt das Bookmarklet; es steht dort, wo man Links hinzufügt.
  bookmarkletCard() {
    return `<div class="card ffx-form"><h3>${esc(this.t('bm'))}</h3>
      <p class="dim ffx-small">${esc(this.t('bmHint'))}</p>
      <p>${this.bookmarkletLink()}</p>
      <p class="dim ffx-small">${esc(this.t('bmManual'))}</p></div>`
  }

  bookmarkletLink() {
    return `<a class="ffx-bm" href="${esc(this.bookmarklet())}" draggable="true">${esc(this.t('bmLink'))}</a>`
  }

  renderAdd() {
    const f = this.form || {}
    const n = countLinks(f.text || '')
    this.innerHTML = `${this.head('')}<form class="card ffx-form" data-form="add">
      <label>${esc(this.t('linksLabel'))}<textarea name="text" rows="10" class="ffx-mono" placeholder="https://...">${esc(f.text || '')}</textarea></label>
      <span class="dim ffx-small"><span data-found>${esc(this.t('found', { n }))}</span>. ${esc(this.t('linksHint'))}</span>
      <label>${esc(this.t('name'))}<input name="name" value="${esc(f.name || '')}" maxlength="200" placeholder="${esc(this.t('nameHint'))}"></label>
      <label>${esc(this.t('folder'))}<input name="folder" value="${esc(f.folder || '')}" maxlength="200" placeholder="${esc(this.t('folderHint'))}"></label>
      <label>${esc(this.t('password'))}<input name="password" value="${esc(f.password || '')}" maxlength="200" autocomplete="off" placeholder="${esc(this.t('passwordHint'))}"></label>
      <label class="ffx-check"><input type="checkbox" name="extract" ${f.extract ? 'checked' : ''}> ${esc(this.t('extract'))}</label>
      <div class="ffx-actions"><button class="accent" type="submit">${esc(this.t('start'))}</button></div>
    </form>${this.bookmarkletCard()}`
    this.bind()
  }

  renderSettings() {
    const f = this.form
    if (!f) {
      this.innerHTML = `${this.head('')}<p class="dim">${esc(this.t('loading'))}</p>`
      return
    }
    this.innerHTML = `${this.head('')}<form class="card ffx-form" data-form="settings">
      <label>${esc(this.t('parallel'))}<input type="number" name="parallel" min="1" max="10" value="${esc(f.parallel)}"></label>
      <label>${esc(this.t('speedLimit'))}<input type="number" name="speedLimit" min="0" value="${esc(f.speedLimit)}"></label>
      <label>${esc(this.t('retries'))}<input type="number" name="retries" min="0" max="20" value="${esc(f.retries)}"></label>
      <label class="ffx-check"><input type="checkbox" name="extract" ${f.extract ? 'checked' : ''}> ${esc(this.t('extractDefault'))}</label>
      <label class="ffx-check"><input type="checkbox" name="deleteArchives" ${f.deleteArchives ? 'checked' : ''}> ${esc(this.t('deleteArchives'))}</label>
      <label>${esc(this.t('passwords'))}<textarea name="passwords" rows="6" class="ffx-mono" autocomplete="off">${esc(f.passwords)}</textarea></label>
      <span class="dim ffx-small">${esc(this.t('passwordsHint'))}</span>
      <div class="ffx-actions"><button class="accent" type="submit">${esc(this.t('save'))}</button>${this.notice ? `<span class="dim">${esc(this.notice)}</span>` : ''}</div>
    </form>${this.toolsCard()}
`
    this.bind()
    this.bindTools()
  }

  renderHosters() {
    this.innerHTML = `${this.head('')}${this.renderServices()}`
    this.bind()
    this.bindServices()
  }

  async clearDone(n) {
    if (!(await this.ferrumnix.confirm(this.t('clearDoneAsk', { n })))) return
    try {
      await this.ferrumnix.post('/packages/clear-done', {})
    } catch (err) {
      this.error = this.errText(err)
    }
    this.load()
  }

  renderServices() {
    if (!this.services) return `<div class="card ffx-form"><h3>${esc(this.t('acc'))}</h3><p class="dim">${esc(this.t('loading'))}</p></div>`
    const rows = this.services.map((v, i) => {
      let status = `<span class="dim">${esc(this.t('svcNone'))}</span>`
      if (v.configured && v.error) status = `<span class="ffx-err">${esc(this.t('svcErr', { err: this.errText(v.error) }))}</span>`
      else if (v.configured && v.account) {
        const a = v.account
        const bits = []
        if (a.user) bits.push(this.t('svcOk', { user: a.user }))
        if (a.premium) bits.push(a.expires ? this.t('svcPremium', { until: new Date(a.expires).toLocaleDateString(locale) }) : this.t('svcPremiumOpen'))
        else bits.push(this.t('svcFree'))
        status = `<span>${esc(bits.join(', '))}</span>`
      } else if (v.configured) status = `<span>${esc(this.t('svcPremiumOpen'))}</span>`
      const edit = this.editSvc === v.id
      const form = !edit ? '' : `<form class="ffx-svcform" data-svcform="${esc(v.id)}">
        ${v.login
          ? `<label>${esc(this.t('svcUser'))}<input name="user" autocomplete="off" maxlength="200" required></label>
             <label>${esc(this.t('svcPassword'))}<input name="password" type="password" autocomplete="new-password" maxlength="500" required></label>`
          : `<label>${esc(this.t('svcToken'))}<input name="token" type="password" autocomplete="off" maxlength="300" class="ffx-mono" required></label>`}
        ${SERVICES[v.id]?.help ? `<span class="dim ffx-small">${esc(SERVICES[v.id].help)}</span>` : ''}
        <div class="ffx-actions"><button class="accent" type="submit">${esc(this.t('svcSave'))}</button><button type="button" data-svccancel>${esc(this.t('svcCancel'))}</button></div>
        ${this.svcError ? `<p class="ffx-err">${esc(this.svcError)}</p>` : ''}
      </form>`
      return `<div class="ffx-svc">
        <div class="ffx-svchead">
          <span class="ffx-dot ${v.configured ? (v.error ? 'error' : 'ok') : 'off'}"></span>
          <strong class="ffx-svcname">${esc(v.name)}</strong>
          <span class="ffx-grow ffx-small">${status}</span>
          <button class="plain" type="button" data-svcmove="${esc(v.id)}" data-dir="-1" title="${esc(this.t('svcUp'))}" ${i === 0 ? 'disabled' : ''}>&#9650;</button>
          <button class="plain" type="button" data-svcmove="${esc(v.id)}" data-dir="1" title="${esc(this.t('svcDown'))}" ${i === this.services.length - 1 ? 'disabled' : ''}>&#9660;</button>
          ${edit ? '' : `<button type="button" data-svcedit="${esc(v.id)}">${esc(v.configured ? this.t('svcChange') : this.t('svcSetup'))}</button>`}
          ${v.configured && !edit ? `<button type="button" data-svcremove="${esc(v.id)}">${esc(this.t('svcRemove'))}</button>` : ''}
        </div>${form}
      </div>`
    })
    return `<div class="card ffx-form"><h3>${esc(this.t('acc'))}</h3>
      <p class="dim ffx-small">${esc(this.t('accHint'))}</p>
      ${!this.editSvc && this.svcError ? `<p class="ffx-err">${esc(this.svcError)}</p>` : ''}
      <div class="ffx-svcs">${rows.join('')}</div></div>`
  }

  bindServices() {
    this.querySelectorAll('[data-svcedit]').forEach((b) => b.addEventListener('click', () => {
      this.editSvc = b.dataset.svcedit
      this.svcError = ''
      this.render()
      this.querySelector('[data-svcform] input')?.focus()
    }))
    this.querySelector('[data-svccancel]')?.addEventListener('click', () => {
      this.editSvc = this.svcError = ''
      this.render()
    })
    const f = this.querySelector('form[data-svcform]')
    f?.addEventListener('submit', async (e) => {
      e.preventDefault()
      const id = f.dataset.svcform
      const d = new FormData(f)
      const body = {}
      for (const k of ['token', 'user', 'password']) if (d.has(k)) body[k] = d.get(k)
      try {
        const v = await this.ferrumnix.api('PUT', '/services/' + encodeURIComponent(id), body)
        this.services = this.services.map((x) => (x.id === id ? { ...x, ...v, error: '' } : x))
        this.editSvc = this.svcError = ''
      } catch (err) {
        this.svcError = this.errText(err)
      }
      this.render()
    })
    this.querySelectorAll('[data-svcremove]').forEach((b) => b.addEventListener('click', async () => {
      const id = b.dataset.svcremove
      const v = this.services.find((x) => x.id === id)
      if (!(await this.ferrumnix.confirm(this.t('svcRemoveAsk', { name: v?.name || id }), { danger: true }))) return
      try {
        await this.ferrumnix.api('DELETE', '/services/' + encodeURIComponent(id))
        this.services = this.services.map((x) => (x.id === id ? { ...x, configured: false, account: undefined, error: '' } : x))
        this.svcError = ''
      } catch (err) {
        this.svcError = this.errText(err)
      }
      this.render()
    }))
    this.querySelectorAll('[data-svcmove]').forEach((b) => b.addEventListener('click', () => this.moveService(b.dataset.svcmove, Number(b.dataset.dir))))
  }

  async moveService(id, dir) {
    const list = [...this.services]
    const i = list.findIndex((x) => x.id === id)
    const j = i + dir
    if (i < 0 || j < 0 || j >= list.length) return
    ;[list[i], list[j]] = [list[j], list[i]]
    const prev = this.services
    this.services = list
    this.render()
    try {
      const s = { ...this.state.settings, services: list.map((x) => x.id) }
      await this.ferrumnix.api('PUT', '/settings', s)
      this.state.settings = s
    } catch (err) {
      this.services = prev
      this.svcError = this.errText(err)
      this.render()
    }
  }

  bind() {
    // Nur zum Ziehen in die Lesezeichenleiste; hier angeklickt tut es nichts.
    this.querySelectorAll('.ffx-bm').forEach((b) => b.addEventListener('click', (e) => e.preventDefault()))
    this.querySelectorAll('[data-go]').forEach((b) => b.addEventListener('click', () => this.ferrumnix.navigate(b.dataset.go)))
    this.querySelectorAll('[data-pkg]').forEach((b) => b.addEventListener('click', () => this.packageAction(b.dataset.pkg, b.dataset.act)))
    this.querySelectorAll('[data-link]').forEach((b) => b.addEventListener('click', () => this.linkAction(b.dataset.link, b.dataset.act)))
    this.querySelector('[data-act="toggleAll"]')?.addEventListener('click', () => this.toggleAll())
    const sf = this.querySelector('form[data-solve]')
    if (sf) {
      sf.querySelector('textarea').addEventListener('input', (e) => (this.solveText = e.target.value))
      sf.querySelector('[data-solvecancel]').addEventListener('click', () => {
        this.solving = this.solveText = ''
        this.render()
      })
      sf.addEventListener('submit', async (e) => {
        e.preventDefault()
        try {
          await this.ferrumnix.post('/links/' + encodeURIComponent(sf.dataset.solve) + '/solve', { text: this.solveText })
          this.solving = this.solveText = ''
          this.error = ''
        } catch (err) {
          this.error = this.errText(err)
        }
        this.load()
      })
    }
    const form = this.querySelector('form[data-form]')
    if (!form) return
    form.addEventListener('input', () => {
      const d = new FormData(form)
      if (form.dataset.form === 'add') {
        this.form = { text: d.get('text'), name: d.get('name'), folder: d.get('folder'), password: d.get('password'), extract: d.get('extract') === 'on' }
        const el = this.querySelector('[data-found]')
        if (el) el.textContent = this.t('found', { n: countLinks(this.form.text) })
      } else {
        this.form = { ...this.form, parallel: d.get('parallel'), speedLimit: d.get('speedLimit'), retries: d.get('retries'), extract: d.get('extract') === 'on', deleteArchives: d.get('deleteArchives') === 'on', passwords: d.get('passwords') }
      }
    })
    form.addEventListener('submit', (e) => {
      e.preventDefault()
      form.dispatchEvent(new Event('input'))
      if (form.dataset.form === 'add') this.submitAdd()
      else this.submitSettings()
    })
  }

  async submitAdd() {
    try {
      await this.ferrumnix.post('/packages', this.form)
      this.form = null
      this.ferrumnix.navigate('')
    } catch (err) {
      this.error = this.errText(err)
      this.render()
    }
  }

  async submitSettings() {
    const f = this.form
    const body = {
      parallel: Number(f.parallel), speedLimit: Number(f.speedLimit), retries: Number(f.retries), extract: !!f.extract, deleteArchives: !!f.deleteArchives,
      passwords: String(f.passwords || '').split('\n').map((s) => s.replace(/\r$/, '')).filter((s) => s !== ''), paused: !!this.state?.settings?.paused, services: this.state?.settings?.services || [],
    }
    try {
      await this.ferrumnix.api('PUT', '/settings', body)
      this.error = ''
      this.notice = this.t('saved')
    } catch (err) {
      this.error = this.errText(err)
      this.notice = ''
    }
    this.render()
  }

  async toggleAll() {
    const s = { ...this.state.settings, paused: !this.state.settings.paused }
    try {
      await this.ferrumnix.api('PUT', '/settings', s)
    } catch (err) {
      this.error = this.errText(err)
    }
    this.load()
  }

  async packageAction(id, act) {
    if (act === 'details') {
      const p = this.state.packages.find((x) => x.id === id)
      const shown = this.open.has(id) || (p && p.links.some((l) => l.state === 'solve') && !this.closed.has(id))
      if (shown) {
        this.open.delete(id)
        this.closed.add(id)
      } else {
        this.open.add(id)
        this.closed.delete(id)
      }
      return this.render()
    }
    let body
    if (act === 'forget') {
      act = 'remove'
      body = { deleteFiles: false }
    } else if (act === 'remove') {
      const p = this.state.packages.find((x) => x.id === id)
      const i = await this.ferrumnix.choose(this.t('remove'), this.t('removeAsk', { name: p?.name || '' }) + ' ' + this.t('removeHint'), [this.t('removeKeep'), this.t('removeDelete')])
      if (i < 0) return
      body = { deleteFiles: i === 1 }
    }
    try {
      await this.ferrumnix.post(`/packages/${encodeURIComponent(id)}/${act}`, body)
      this.error = ''
    } catch (err) {
      this.error = this.errText(err)
    }
    this.load()
  }

  async linkAction(id, act) {
    if (act === 'paste') {
      this.solving = id
      this.solveText = ''
      this.render()
      const f = this.querySelector('form[data-solve]')
      f?.querySelector('textarea')?.focus()
      return
    }
    try {
      await this.ferrumnix.post(`/links/${encodeURIComponent(id)}/${act}`)
      this.error = ''
    } catch (err) {
      this.error = this.errText(err)
    }
    this.load()
  }

  styles() {
    return `<style>
      ferrumfix-downloads { display: block; }
      ferrumfix-downloads .ffx-top { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin: 0 0 12px; }
      ferrumfix-downloads .ffx-top h2 { margin: 0 0 0 4px; font-size: 1.1rem; }
      ferrumfix-downloads .ffx-grow { flex: 1; }
      ferrumfix-downloads .ffx-list { display: flex; flex-direction: column; gap: 10px; max-width: 1100px; }
      ferrumfix-downloads .ffx-pkg { display: flex; flex-direction: column; gap: 8px; padding: 14px 16px; }
      ferrumfix-downloads .ffx-empty { padding: 24px; text-align: center; }
      ferrumfix-downloads .ffx-head { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
      ferrumfix-downloads .ffx-name { overflow-wrap: anywhere; }
      ferrumfix-downloads .ffx-dot { width: 10px; height: 10px; border-radius: 50%; background: var(--accent); flex: none; }
      ferrumfix-downloads .ffx-dot.ok { background: var(--ok, #22c55e); }
      ferrumfix-downloads .ffx-dot.error { background: var(--danger, #e5484d); }
      ferrumfix-downloads .ffx-row { display: flex; align-items: center; gap: 10px; }
      ferrumfix-downloads .ffx-bar { flex: 1; height: 6px; border-radius: 3px; background: var(--surface-2); overflow: hidden; min-width: 80px; max-width: 520px; }
      ferrumfix-downloads .ffx-bar > span { display: block; height: 100%; background: var(--accent); }
      ferrumfix-downloads .ffx-bar > span.ok { background: var(--ok, #22c55e); }
      ferrumfix-downloads .ffx-bar > span.error { background: var(--danger, #e5484d); }
      ferrumfix-downloads .ffx-pct { width: 44px; text-align: right; color: var(--text-dim); font-size: 0.85rem; }
      ferrumfix-downloads .ffx-small { font-size: 0.85rem; }
      ferrumfix-downloads .ffx-actions { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
      ferrumfix-downloads .ffx-links { display: flex; flex-direction: column; gap: 8px; border-top: 1px solid var(--border); padding-top: 10px; }
      ferrumfix-downloads .ffx-link { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 2px 12px; }
      ferrumfix-downloads .ffx-lname { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 0.9rem; }
      ferrumfix-downloads .ffx-link .ffx-row { grid-column: 1; }
      ferrumfix-downloads .ffx-lact { grid-column: 2; grid-row: 1 / span 2; display: flex; gap: 4px; align-items: center; }
      ferrumfix-downloads button.plain { background: none; border: none; color: var(--text-dim); padding: 4px 6px; cursor: pointer; }
      ferrumfix-downloads button.plain:hover { color: var(--accent); }
      ferrumfix-downloads .ffx-form { display: flex; flex-direction: column; gap: 10px; padding: 16px 18px; max-width: 900px; margin-bottom: 12px; }
      ferrumfix-downloads .ffx-form h3 { margin: 0; font-size: 1rem; }
      ferrumfix-downloads .ffx-form p { margin: 0; }
      ferrumfix-downloads .ffx-form label { display: flex; flex-direction: column; gap: 4px; }
      ferrumfix-downloads .ffx-form label.ffx-check { flex-direction: row; align-items: center; gap: 8px; }
      ferrumfix-downloads .ffx-form input:not([type=checkbox]) { max-width: 520px; }
      ferrumfix-downloads .ffx-mono { font-family: var(--font-mono, ui-monospace, monospace); font-size: 0.85rem; }
      ferrumfix-downloads .ffx-warn { color: var(--warn, #d29922); margin: 0 0 10px; }
      ferrumfix-downloads .ffx-err { color: var(--danger, #e5484d); }
      ferrumfix-downloads .ffx-dot.off { background: var(--border); }
      ferrumfix-downloads a.ffx-a { text-decoration: none; display: inline-block; }
      ferrumfix-downloads .ffx-solvehint { grid-column: 1 / -1; }
      ferrumfix-downloads .ffx-solve { grid-column: 1 / -1; display: flex; flex-direction: column; gap: 8px; }
      ferrumfix-downloads .ffx-picks { display: flex; flex-direction: column; gap: 4px; max-height: 50vh; overflow: auto; }
      ferrumfix-downloads .ffx-pick { gap: 8px; }
      ferrumfix-downloads .ffx-url { overflow-wrap: anywhere; }
      ferrumfix-downloads a.ffx-bm { display: inline-block; white-space: nowrap; padding: 8px 14px; border-radius: 999px; background: var(--accent); color: var(--accent-text, #fff); text-decoration: none; font-weight: 600; cursor: grab; }
      ferrumfix-downloads .ffx-solvehint a.ffx-bm { padding: 3px 10px; margin-left: 4px; }
      ferrumfix-downloads .ffx-svcs { display: flex; flex-direction: column; }
      ferrumfix-downloads .ffx-svc { border-top: 1px solid var(--border); padding: 10px 0; display: flex; flex-direction: column; gap: 10px; }
      ferrumfix-downloads .ffx-svc:first-child { border-top: none; }
      ferrumfix-downloads .ffx-svchead { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
      ferrumfix-downloads .ffx-svcname { min-width: 110px; }
      ferrumfix-downloads .ffx-svcform { display: flex; flex-direction: column; gap: 10px; padding-left: 20px; }
      ferrumfix-downloads button.plain:disabled { opacity: 0.35; cursor: default; }
      @media (max-width: 700px) {
        ferrumfix-downloads .ffx-link { grid-template-columns: minmax(0, 1fr); }
        ferrumfix-downloads .ffx-lact { grid-column: 1; grid-row: auto; justify-content: flex-end; }
        ferrumfix-downloads .ffx-link .ffx-row { flex-wrap: wrap; }
        ferrumfix-downloads .ffx-link .ffx-bar { flex-basis: 100%; max-width: none; }
      }
    </style>`
  }
}

if (!customElements.get('ferrumfix-downloads')) customElements.define('ferrumfix-downloads', FerrumFixDownloads)
