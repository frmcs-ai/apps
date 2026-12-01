module github.com/mmt-studio/railway-apps-go/services/incident-bridge

go 1.21

require (
	github.com/makemytechnology/mmt-app-commons v0.0.0-00010101000000-000000000000
	github.com/makemytechnology/mmt-mcx v0.0.0-00010101000000-000000000000
)

replace (
	github.com/makemytechnology/mmt-app-commons => ../../../third_party/mmt-app-commons
	github.com/makemytechnology/mmt-mcx => ../../../third_party/mmt-mcx
)
