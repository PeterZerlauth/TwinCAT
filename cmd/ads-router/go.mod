module github.com/PeterZerlauth/TwinCAT/cmd/ads-router

go 1.27.5

require (
	github.com/PeterZerlauth/TwinCAT v0.0.0
	github.com/kardianos/service v1.3.0
)

require golang.org/x/sys v0.34.0 // indirect

replace github.com/PeterZerlauth/TwinCAT => ../..
