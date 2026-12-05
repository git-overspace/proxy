package main

import (
	"fmt"

	"github.com/pelletier/go-toml"

	app "git.overspace/proxy/internal"

	"git.overspace/utils/config"
	"git.overspace/utils/log"
)

type tomlFormat struct{}

func (tomlFormat) Decode(data []byte) (map[string]any, error) {
	tree, err := toml.LoadBytes(data)
	if err != nil {
		return nil, err
	}
	return tree.ToMap(), nil
}

func (tomlFormat) Encode(values map[string]any, comments map[string]string) ([]byte, error) {
	tree, err := toml.TreeFromMap(values)
	if err != nil {
		return nil, err
	}
	for key, comment := range comments {
		if tree.Has(key) {
			tree.SetWithComment(key, comment, false, tree.Get(key))
		}
	}
	data, err := tree.ToTomlString()
	return []byte(data), err
}

// loadConfig загружает конфигурацию приложения.
func loadConfig(appName string, log log.Logger) (*app.Config, error) {
	cfg := app.Config{}

	filename, err := config.Load(&cfg, appName, "config.toml", tomlFormat{}, flagConfig)
	if err != nil {
		return nil, err
	}
	if filename != "" {
		log.Printf("Loaded configuration from: %s", filename)
	} else {
		if flagConfig == "" {
			log.Printf("Configuration file not found; used default")
		} else {
			return nil, fmt.Errorf("config file %s not found", flagConfig)
		}
	}
	if err := applyFlags(&cfg); err != nil {
		return nil, err
	}

	if flagConfigSave {
		if filename, err := config.Save(&cfg, appName, "config.toml", tomlFormat{}, flagConfig); err != nil {
			return nil, err
		} else {
			log.Printf("Configurations saved to file: %s", filename)
		}
	}

	return &cfg, nil
}
