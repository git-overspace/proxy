package simple

import "git.overspace/proxy"

type testConfig proxy.SimpleConfig

func (c testConfig) SimpleConfig() proxy.SimpleConfig       { return proxy.SimpleConfig(c) }
func (c testConfig) SelectiveConfig() proxy.SelectiveConfig { return proxy.SelectiveConfig{} }
