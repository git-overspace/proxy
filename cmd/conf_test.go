package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfigAddressPrecedence(t *testing.T) {
	const fileAddress = "127.0.0.1:5081"
	const flagDefault = "[::1]:8080"
	const flagOverride = "127.0.0.1:5082"
	for _, test := range []struct {
		name, addressInFile, addressFlag, want string
	}{
		{name: "address from file", addressInFile: fileAddress, want: fileAddress},
		{name: "explicit flag", addressInFile: fileAddress, addressFlag: flagOverride, want: flagOverride},
		{name: "default when missing", want: flagDefault},
	} {
		t.Run(test.name, func(t *testing.T) {
			originalFlags, originalAddress := flag.CommandLine, flagAddress
			t.Cleanup(func() { flag.CommandLine, flagAddress = originalFlags, originalAddress })
			flag.CommandLine = flag.NewFlagSet(t.Name(), flag.ContinueOnError)
			flag.StringVar(&flagAddress, "addr", flagDefault, "")
			if test.addressFlag != "" {
				if err := flag.Set("addr", test.addressFlag); err != nil {
					t.Fatal(err)
				}
			}
			filename := filepath.Join(t.TempDir(), "config.toml")
			var document string
			if test.addressInFile != "" {
				document = `address = "` + test.addressInFile + `"`
			}
			if err := os.WriteFile(filename, []byte(document), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := loadConfig(filename)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Address != test.want {
				t.Errorf("Address = %q, want %q", cfg.Address, test.want)
			}
		})
	}
}

func TestLoadConfigRejectsUnknownSettingWithoutReplacingFile(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "config.toml")
	const document = "adress = \"127.0.0.1:5081\"\n"
	if err := os.WriteFile(filename, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := loadConfig(filename); cfg != nil || err == nil || !strings.Contains(err.Error(), "adress") {
		t.Fatalf("loadConfig() = %v, %v; want an unknown setting error", cfg, err)
	}
	data, err := os.ReadFile(filename)
	if err != nil || string(data) != document {
		t.Errorf("configuration file = %q, %v; want original contents", data, err)
	}
}
