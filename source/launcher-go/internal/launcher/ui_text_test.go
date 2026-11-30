package launcher

import "testing"

func TestLauncherHasCompleteCopyForEveryGameLanguage(t *testing.T) {
	for _, language := range SupportedLauncherLanguages() {
		text := TextForLanguage(language)
		for name, value := range map[string]string{
			"tagline": text.Tagline, "section": text.Section, "first run": text.FirstRun,
			"ready": text.Ready, "offline": text.Offline, "error": text.Error,
			"playing": text.Playing, "checking": text.Checking, "downloading": text.Downloading,
			"download file": text.DownloadFile, "sending": text.Sending, "retry": text.SavedRetry,
			"play": text.Play, "almost ready": text.AlmostReady, "check again": text.CheckAgain,
			"open notes": text.OpenNotes, "tester ID": text.TesterLabel,
			"pending tester ID": text.TesterPending, "all set": text.AllSet, "firewall": text.Firewall,
		} {
			if value == "" {
				t.Errorf("%s translation missing in %s", name, language)
			}
		}
	}
}

func TestLauncherUnknownLanguageFallsBackToEnglish(t *testing.T) {
	if got, want := TextForLanguage("xx-ZZ"), TextForLanguage("en"); got != want {
		t.Fatalf("unknown locale text=%+v, want English %+v", got, want)
	}
}
