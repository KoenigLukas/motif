package trustpage

// IDs of the devices with instructions, in both languages.
const (
	ios     = "ios"
	android = "android"
	mac     = "mac"
	windows = "windows"
	firefox = "firefox"
	linux   = "linux"
)

// text is the page in one language. Names of buttons and menus are those of
// the device in that language.
type text struct {
	Lang, OtherLang, OtherName string

	Title, Why, Limits          string
	Download, Called            string
	CheckTitle, Check, CheckWhy string
	DevicesTitle, Remove        string
	Devices                     []instructions
	DoneTitle, Done, OpenMotif  string
}

type instructions struct {
	ID, Name string
	Steps    []step
	Remove   string
}

type step struct {
	Text string
	Code string // a command to copy, below the text
}

var texts = map[string]*text{
	"en": {
		Lang: "en", OtherLang: "de", OtherName: "Deutsch",
		Title:        "Trust motif on this device",
		Why:          "motif runs in your home, not on the internet. Your browser does not know it yet, so it shows a warning. Install the certificate of your motif once on this device, and the warning is gone.",
		Limits:       "The certificate counts only for home addresses. It cannot vouch for any other website.",
		Download:     "Download certificate",
		Called:       "Your device lists it as",
		CheckTitle:   "Check that it is yours",
		Check:        "Before you trust the certificate, compare its SHA-256 fingerprint with the one of your server. The steps below say where your device shows it. On the server, this command prints it in the line “home certificate authority”:",
		CheckWhy:     "This page does not show the fingerprint. It opens without encryption, so a forged page could show a forged fingerprint: the page cannot vouch for itself. If the two differ, do not trust the certificate and remove it.",
		DevicesTitle: "Steps for your device",
		Remove:       "Remove it again:",
		Devices: []instructions{
			{ID: ios, Name: "iPhone and iPad", Steps: []step{
				{Text: "Open this page in Safari. Other browsers cannot install the certificate."},
				{Text: "Tap “Download certificate” and allow the download of the profile."},
				{Text: "Open Settings and tap “Profile Downloaded”. You also find it under General, VPN & Device Management."},
				{Text: "Tap “More Details”, then the certificate, and compare the SHA-256 fingerprint."},
				{Text: "Go back, tap “Install” and follow the steps."},
				{Text: "Open Settings, General, About, Certificate Trust Settings. Switch the certificate on. Without this step the warning stays."},
				{Text: "Your device now warns that others could see private data sent to websites. It says this for every certificate that you install yourself; yours counts only for home addresses. Tap “Continue”."},
			}, Remove: "Settings, General, VPN & Device Management. Tap the profile, then “Remove Profile”."},
			{ID: android, Name: "Android", Steps: []step{
				{Text: "Tap “Download certificate”."},
				{Text: "Open Settings and search for “CA certificate”."},
				{Text: "Tap “CA certificate”, then “Install anyway”, and choose the file motif.crt."},
				{Text: "Search the settings for “Trusted credentials”, open “User” and tap the certificate. Compare the SHA-256 fingerprint. If it differs, remove the certificate there."},
				{Text: "Android may now show a notice that the network may be monitored. It shows this for every certificate that you install yourself."},
				{Text: "Use Chrome or the browser of your phone. Firefox on Android does not use the certificate by itself."},
			}, Remove: "Search the settings for “Trusted credentials”, open “User”, tap the certificate, then “Remove”."},
			{ID: mac, Name: "Mac", Steps: []step{
				{Text: "Is this an iPad? Then follow the steps for iPhone and iPad."},
				{Text: "Click “Download certificate”. Then open Keychain Access: press Command and Space, type its name and press Return."},
				{Text: "Click “login” in the list on the left. Then open the file motif.crt. If macOS asks for a keychain, choose “login”."},
				{Text: "“Error: -25294” means that another keychain was selected, mostly iCloud, which takes no certificates. Click “login” and open the file again."},
				{Text: "Double-click the certificate in Keychain Access and compare the SHA-256 fingerprint at the end of the details."},
				{Text: "Open “Trust” in the same window and set “When using this certificate” to “Always Trust”."},
				{Text: "Close the window and confirm with your password. Then restart the browser."},
			}, Remove: "Open Keychain Access, find the certificate and delete it."},
			{ID: windows, Name: "Windows", Steps: []step{
				{Text: "Click “Download certificate” and keep the file motif.crt."},
				{Text: "Windows shows only a shorter SHA-1 fingerprint. For the SHA-256 fingerprint, open Terminal in the Downloads folder, run this command and compare. Colons and capital letters make no difference:", Code: "certutil -hashfile motif.crt SHA256"},
				{Text: "Open the file and click “Install Certificate”. Choose “Current User”."},
				{Text: "Choose “Place all certificates in the following store”, click “Browse” and choose “Trusted Root Certification Authorities”."},
				{Text: "Finish and confirm the security warning with “Yes”. Then restart the browser."},
			}, Remove: "Open the Start menu, type certmgr.msc and open it. Under Trusted Root Certification Authorities, Certificates, delete the certificate."},
			{ID: firefox, Name: "Firefox on a computer", Steps: []step{
				{Text: "On Windows and Mac, follow the steps for Windows or Mac first and restart Firefox. That is often enough. If the warning stays, or on Linux, go on here."},
				{Text: "Click “Download certificate”. If Firefox asks right away whether to trust it, go on with step 4."},
				{Text: "Open Settings, Privacy & Security, “View Certificates”. Under “Authorities”, click “Import” and choose the file motif.crt."},
				{Text: "Click “View” and compare the SHA-256 fingerprint."},
				{Text: "Tick “Trust this CA to identify websites” and confirm."},
			}, Remove: "Settings, Privacy & Security, “View Certificates”, “Authorities”. Choose the certificate, then “Delete or Distrust”."},
			{ID: linux, Name: "Linux with Chrome or Chromium", Steps: []step{
				{Text: "Click “Download certificate”."},
				{Text: "Run this command in the download folder and compare the SHA-256 fingerprint. Colons and capital letters make no difference:", Code: "sha256sum motif.crt"},
				{Text: "Open the browser settings, Privacy and security, Security, “Manage certificates”."},
				{Text: "Import the file motif.crt as a trusted certificate. Older versions call the place “Authorities” and ask what to trust: choose websites."},
				{Text: "Restart the browser."},
			}, Remove: "Delete the certificate in the same place."},
		},
		DoneTitle: "Done?",
		Done:      "Open motif. The warning should be gone. If it stays, restart the browser first.",
		OpenMotif: "Open motif",
	},
	"de": {
		Lang: "de", OtherLang: "en", OtherName: "English",
		Title:        "motif auf diesem Gerät vertrauen",
		Why:          "motif läuft bei dir zu Hause, nicht im Internet. Dein Browser kennt es noch nicht und zeigt deshalb eine Warnung. Installiere das Zertifikat deines motif einmal auf diesem Gerät, dann ist die Warnung weg.",
		Limits:       "Das Zertifikat gilt nur für Adressen bei dir zu Hause. Für andere Websites kann es nicht bürgen.",
		Download:     "Zertifikat laden",
		Called:       "Dein Gerät führt es als",
		CheckTitle:   "Prüfe, ob es deines ist",
		Check:        "Vergleiche den SHA-256-Fingerabdruck des Zertifikats mit dem deines Servers, bevor du ihm vertraust. Wo dein Gerät ihn zeigt, steht unten in den Schritten. Auf dem Server gibt ihn dieser Befehl in der Zeile „home certificate authority“ aus:",
		CheckWhy:     "Diese Seite zeigt den Fingerabdruck nicht. Sie wird ohne Verschlüsselung geladen, eine gefälschte Seite könnte also auch einen gefälschten Fingerabdruck zeigen: Die Seite kann nicht für sich selbst bürgen. Sind die beiden verschieden, vertraue dem Zertifikat nicht und entferne es.",
		DevicesTitle: "Schritte für dein Gerät",
		Remove:       "Wieder entfernen:",
		Devices: []instructions{
			{ID: ios, Name: "iPhone und iPad", Steps: []step{
				{Text: "Öffne diese Seite in Safari. Andere Browser können das Zertifikat nicht installieren."},
				{Text: "Tippe auf „Zertifikat laden“ und erlaube den Download des Profils."},
				{Text: "Öffne die Einstellungen und tippe auf „Profil geladen“. Du findest es auch unter Allgemein, VPN und Geräteverwaltung."},
				{Text: "Tippe auf „Mehr Details“, dann auf das Zertifikat, und vergleiche den SHA-256-Fingerabdruck."},
				{Text: "Geh zurück, tippe auf „Installieren“ und folge den Schritten."},
				{Text: "Öffne Einstellungen, Allgemein, Info, Zertifikatsvertrauenseinstellungen. Schalte das Zertifikat ein. Ohne diesen Schritt bleibt die Warnung."},
				{Text: "Dein Gerät warnt jetzt, dass andere private Daten sehen könnten, die an Websites geschickt werden. Das sagt es bei jedem Zertifikat, das du selbst installierst; deines gilt nur für Adressen bei dir zu Hause. Tippe auf „Weiter“."},
			}, Remove: "Einstellungen, Allgemein, VPN und Geräteverwaltung. Tippe auf das Profil, dann auf „Profil entfernen“."},
			{ID: android, Name: "Android", Steps: []step{
				{Text: "Tippe auf „Zertifikat laden“."},
				{Text: "Öffne die Einstellungen und suche nach „CA-Zertifikat“."},
				{Text: "Tippe auf „CA-Zertifikat“, dann auf „Trotzdem installieren“, und wähle die Datei motif.crt."},
				{Text: "Suche in den Einstellungen nach „Vertrauenswürdige Anmeldedaten“, öffne „Nutzer“ und tippe auf das Zertifikat. Vergleiche den SHA-256-Fingerabdruck. Ist er anders, entferne das Zertifikat dort."},
				{Text: "Android zeigt danach vielleicht den Hinweis, dass das Netzwerk überwacht werden kann. Das zeigt es bei jedem Zertifikat, das du selbst installierst."},
				{Text: "Nimm Chrome oder den Browser deines Handys. Firefox auf Android nutzt das Zertifikat nicht von selbst."},
			}, Remove: "Suche in den Einstellungen nach „Vertrauenswürdige Anmeldedaten“, öffne „Nutzer“, tippe auf das Zertifikat und dann auf „Entfernen“."},
			{ID: mac, Name: "Mac", Steps: []step{
				{Text: "Ist das ein iPad? Dann folge den Schritten für iPhone und iPad."},
				{Text: "Klicke auf „Zertifikat laden“. Öffne dann die Schlüsselbundverwaltung: Drücke Befehl und Leertaste, tippe ihren Namen und drücke Return."},
				{Text: "Klicke links in der Liste auf „Anmeldung“. Öffne dann die Datei motif.crt. Fragt macOS nach einem Schlüsselbund, wähle „Anmeldung“."},
				{Text: "„Fehler: -25294“ heißt, dass ein anderer Schlüsselbund ausgewählt war, meist iCloud, der keine Zertifikate annimmt. Klicke auf „Anmeldung“ und öffne die Datei noch einmal."},
				{Text: "Doppelklicke in der Schlüsselbundverwaltung auf das Zertifikat und vergleiche den SHA-256-Fingerabdruck am Ende der Details."},
				{Text: "Öffne im selben Fenster „Vertrauen“ und stelle „Bei Verwendung dieses Zertifikats“ auf „Immer vertrauen“."},
				{Text: "Schließe das Fenster und bestätige mit deinem Passwort. Starte dann den Browser neu."},
			}, Remove: "Öffne die Schlüsselbundverwaltung, suche das Zertifikat und lösche es."},
			{ID: windows, Name: "Windows", Steps: []step{
				{Text: "Klicke auf „Zertifikat laden“ und behalte die Datei motif.crt."},
				{Text: "Windows zeigt nur einen kürzeren SHA-1-Fingerabdruck. Für den SHA-256-Fingerabdruck öffne das Terminal im Ordner Downloads, führe diesen Befehl aus und vergleiche. Doppelpunkte und Großbuchstaben spielen keine Rolle:", Code: "certutil -hashfile motif.crt SHA256"},
				{Text: "Öffne die Datei und klicke auf „Zertifikat installieren“. Wähle „Aktueller Benutzer“."},
				{Text: "Wähle „Alle Zertifikate in folgendem Speicher speichern“, klicke auf „Durchsuchen“ und wähle „Vertrauenswürdige Stammzertifizierungsstellen“."},
				{Text: "Schließe ab und bestätige die Sicherheitswarnung mit „Ja“. Starte dann den Browser neu."},
			}, Remove: "Öffne das Startmenü, tippe certmgr.msc ein und öffne es. Lösche das Zertifikat unter Vertrauenswürdige Stammzertifizierungsstellen, Zertifikate."},
			{ID: firefox, Name: "Firefox am Computer", Steps: []step{
				{Text: "Folge unter Windows und am Mac zuerst den Schritten für Windows oder Mac und starte Firefox neu. Das reicht oft. Bleibt die Warnung, oder unter Linux, mach hier weiter."},
				{Text: "Klicke auf „Zertifikat laden“. Fragt Firefox gleich, ob es ihm vertrauen soll, mach mit Schritt 4 weiter."},
				{Text: "Öffne Einstellungen, Datenschutz & Sicherheit, „Zertifikate anzeigen“. Klicke unter „Zertifizierungsstellen“ auf „Importieren“ und wähle die Datei motif.crt."},
				{Text: "Klicke auf „Ansicht“ und vergleiche den SHA-256-Fingerabdruck."},
				{Text: "Setze den Haken bei „Dieser CA vertrauen, um Websites zu identifizieren“ und bestätige."},
			}, Remove: "Einstellungen, Datenschutz & Sicherheit, „Zertifikate anzeigen“, „Zertifizierungsstellen“. Wähle das Zertifikat, dann „Löschen oder Vertrauen entziehen“."},
			{ID: linux, Name: "Linux mit Chrome oder Chromium", Steps: []step{
				{Text: "Klicke auf „Zertifikat laden“."},
				{Text: "Führe diesen Befehl im Download-Ordner aus und vergleiche den SHA-256-Fingerabdruck. Doppelpunkte und Großbuchstaben spielen keine Rolle:", Code: "sha256sum motif.crt"},
				{Text: "Öffne in den Einstellungen des Browsers Datenschutz und Sicherheit, Sicherheit, „Zertifikate verwalten“."},
				{Text: "Importiere die Datei motif.crt als vertrauenswürdiges Zertifikat. Ältere Versionen nennen die Stelle „Zertifizierungsstellen“ und fragen, wofür es gelten soll: Wähle Websites."},
				{Text: "Starte den Browser neu."},
			}, Remove: "Lösche das Zertifikat an derselben Stelle."},
		},
		DoneTitle: "Fertig?",
		Done:      "Öffne motif. Die Warnung sollte weg sein. Bleibt sie, starte zuerst den Browser neu.",
		OpenMotif: "motif öffnen",
	},
}
