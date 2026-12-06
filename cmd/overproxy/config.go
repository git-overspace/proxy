package main

import (
	"fmt"
	"net"
	"time"

	"git.overspace/proxy"
	"git.overspace/utils/config"
	"git.overspace/utils/log"
	"github.com/pelletier/go-toml"
)

// Config задаёт адрес прослушивания, вышестоящий прокси и время на остановку.
type Config struct {
	// Address задаёт TCP-адрес, на котором сервер принимает запросы.
	Address string `mapstructure:",omitempty" comment:"HTTP-proxy listen address."`
	// ShutdownTimeout задаёт верхнюю границу ожидания при остановке.
	ShutdownTimeout time.Duration `mapstructure:",omitempty" comment:"Graceful shutdown timeout."`
	// Rules сопоставляет доменные суффиксы и CIDR-подсети с правилами обработки прокси запросов.
	Rules map[string]string `mapstructure:",omitempty" comment:"Domain suffix and CIDR routing rules."`
}

func (c *Config) validate() error {
	if _, err := net.ResolveTCPAddr("tcp", c.Address); err != nil {
		return fmt.Errorf("wrong address")
	}
	return nil
}

func (c *Config) SimpleConfig() proxy.SimpleConfig { return proxy.SimpleConfig{} }

// SelectiveConfig возвращает конфигурацию селективного обработчика HTTP-proxy запросов.
func (c *Config) SelectiveConfig() proxy.SelectiveConfig {
	return proxy.SelectiveConfig{
		Rules: c.Rules,
	}
}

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
func loadConfig(log log.Logger) (*Config, error) {
	cfg := Config{
		Address:         "[::1]:8080",
		ShutdownTimeout: time.Millisecond * 500,
		Rules:           make(map[string]string),
	}

	filename, err := config.Load(&cfg, appName(), "config.toml", tomlFormat{}, flagConfig)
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
	return &cfg, cfg.validate()
}

func (c *Config) save() (string, error) {
	if filename, err := config.Save(c, appName(), "config.toml", tomlFormat{}, flagConfig); err != nil {
		return "", err
	} else {
		return filename, nil
	}
}
