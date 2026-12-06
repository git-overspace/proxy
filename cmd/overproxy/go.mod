module git.overspace/proxy/cmd

go 1.27.4

require (
	git.overspace/proxy v0.9.2
	git.overspace/utils v0.9.2
	github.com/pelletier/go-toml v1.9.5
)

require (
	github.com/go-viper/mapstructure/v2 v2.5.0 // indirect
	golang.org/x/net v0.63.0 // indirect
)

replace (
	git.overspace/proxy => ../..
	git.overspace/utils => github.com/git-overspace/utils v0.9.2
)
