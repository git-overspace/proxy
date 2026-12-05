module git.overspace/proxy/cmd

go 1.27.3

require (
	git.overspace/proxy v0.0.0
	git.overspace/utils v0.0.0
	github.com/pelletier/go-toml v1.9.5
)

require github.com/go-viper/mapstructure/v2 v2.5.0 // indirect

replace (
	git.overspace/proxy => ..
	git.overspace/utils => github.com/git-overspace/utils v0.0.0-20261205181952-de5347da0b47
)
