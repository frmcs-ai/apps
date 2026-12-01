module github.com/mmt-studio/railway-apps-go/services/advisory-messaging

go 1.21

require github.com/mmt-studio/railway-apps-go/libs/railway-common v0.0.0-00010101000000-000000000000

require github.com/makemytechnology/mmt-app-commons v0.0.0-00010101000000-000000000000

require (
	github.com/makemytechnology/mmt-mcx v0.0.0-00010101000000-000000000000
	github.com/mmt/mmt-studio-core/libs/sip v0.0.0-00010101000000-000000000000
)

require (
	github.com/google/uuid v1.6.0 // indirect
	github.com/mmt/mmt-studio-core/libs/fsm v0.0.0 // indirect
	github.com/mmt/mmt-studio-core/oam v0.0.0 // indirect
)

replace (
	github.com/makemytechnology/mmt-app-commons => ../../../third_party/mmt-app-commons
	github.com/makemytechnology/mmt-mcx => ../../../third_party/mmt-mcx
	github.com/mmt/mmt-studio-core/libs/fsm => ../../../third_party/mmt-studio-core/libs/fsm
	github.com/mmt/mmt-studio-core/libs/sip => ../../../third_party/mmt-studio-core/libs/sip
	github.com/mmt/mmt-studio-core/oam => ../../../third_party/mmt-studio-core/oam
)

require github.com/makemytechnology/mmt-mcx/mcxsip v0.0.0-00010101000000-000000000000

replace github.com/makemytechnology/mmt-mcx/mcxsip => ../../../third_party/mmt-mcx/mcxsip
