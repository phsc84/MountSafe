module github.com/phsc84/mountsafe

go 1.27.5

require (
	github.com/phsc84/safekit v1.0.0
	go.yaml.in/yaml/v4 v4.0.0
	golang.org/x/crypto v0.62.0
	golang.org/x/sys v0.51.0
)

require (
	github.com/BurntSushi/toml v1.6.0 // indirect
	golang.org/x/exp/typeparams v0.0.0-20261221221335-b60be12c2001 // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/telemetry v0.0.0-20261221175618-fabedb13fb02 // indirect
	golang.org/x/tools v0.54.0 // indirect
	golang.org/x/vuln v1.11.0 // indirect
	honnef.co/go/tools v0.8.2 // indirect
)

tool (
	github.com/phsc84/safekit/cmd/ci
	github.com/phsc84/safekit/cmd/licences
	github.com/phsc84/safekit/cmd/quality
	github.com/phsc84/safekit/cmd/winres
	golang.org/x/tools/cmd/deadcode
	golang.org/x/vuln/cmd/govulncheck
	honnef.co/go/tools/cmd/staticcheck
)
