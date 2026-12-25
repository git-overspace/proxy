package main

import (
	"errors"
	"io/fs"

	app "git.overspace/proxy/internal/config"
	"git.overspace/utils/config"
)

// loadConfig загружает конфигурацию приложения.
func loadConfig(filename string) (*app.Config, error) {
	cfg := app.Config{}
	err := config.Load(&cfg, filename)
	if errors.Is(err, fs.ErrNotExist) {
		defaults := app.DefaultConfig()
		if err := config.Save(&defaults, filename); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		err = config.Load(&cfg, filename)
	}
	if err != nil {
		return nil, err
	}
	return &cfg, applyFlags(&cfg)
}
