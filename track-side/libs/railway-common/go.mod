module github.com/mmt-studio/railway-apps-go/libs/railway-common

go 1.21

require golang.org/x/crypto v0.24.0

require github.com/makemytechnology/mmt-mcx v0.0.0-00010101000000-000000000000

replace github.com/makemytechnology/mmt-mcx => ../../../third_party/mmt-mcx

replace (
	github.com/mmt/mmt-studio-core/libs/fsm => ../../../third_party/mmt-studio-core/libs/fsm
	github.com/mmt/mmt-studio-core/libs/sip => ../../../third_party/mmt-studio-core/libs/sip
	github.com/mmt/mmt-studio-core/oam => ../../../third_party/mmt-studio-core/oam
)

require github.com/makemytechnology/mmt-app-commons v0.0.0-00010101000000-000000000000

replace github.com/makemytechnology/mmt-app-commons => ../../../third_party/mmt-app-commons
