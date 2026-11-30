package main

import (
	"encoding/json"
	"os"
	"testing"
)

// T-1067: the Windows resource (VERSIONINFO, manifest, icon) is generated from winres/winres.json into rsrc_windows_amd64.syso;
// its versions must follow LauncherVersion, and the manifest must never ask for admin rights.
func TestWinresMatchesLauncherVersion(t *testing.T) {
	data, err := os.ReadFile("winres/winres.json")
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Manifest map[string]map[string]struct {
			Identity struct {
				Version string `json:"version"`
			} `json:"identity"`
			ExecutionLevel string `json:"execution-level"`
		} `json:"RT_MANIFEST"`
		Version map[string]map[string]struct {
			Fixed struct {
				File    string `json:"file_version"`
				Product string `json:"product_version"`
			} `json:"fixed"`
			Info map[string]map[string]string `json:"info"`
		} `json:"RT_VERSION"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	want := LauncherVersion + ".0"
	m := res.Manifest["#1"]["0409"]
	if m.Identity.Version != want || m.ExecutionLevel != "as invoker" {
		t.Errorf("manifest identity %q level %q, want %q and as invoker", m.Identity.Version, m.ExecutionLevel, want)
	}
	v := res.Version["#1"]["0000"]
	if v.Fixed.File != want || v.Fixed.Product != want {
		t.Errorf("fixed versions %q/%q, want %q", v.Fixed.File, v.Fixed.Product, want)
	}
	info := v.Info["0409"]
	for key, value := range map[string]string{"FileVersion": LauncherVersion, "ProductVersion": LauncherVersion,
		"CompanyName": "Hex & Haggle", "ProductName": "Hex & Haggle Launcher", "OriginalFilename": "HexHaggleLauncher.exe"} {
		if info[key] != value {
			t.Errorf("%s = %q, want %q", key, info[key], value)
		}
	}
	if _, err := os.Stat("rsrc_windows_amd64.syso"); err != nil {
		t.Errorf("generated resource missing: %v", err)
	}
}
