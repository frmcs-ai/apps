module github.com/mmt-studio/railway-apps-go/services/mcdata

go 1.21

require (
	github.com/mmt-studio/railway-apps-go/libs/railway-common v0.0.0-00010101000000-000000000000
	github.com/mmt/mmt-studio-core/libs/sip v0.0.0-00010101000000-000000000000
)

require (
	github.com/google/uuid v1.6.0 // indirect
	github.com/mmt/mmt-studio-core/libs/fsm v0.0.0 // indirect
	github.com/mmt/mmt-studio-core/oam v0.0.0 // indirect
)

// Local replaces — these modules live in sibling Git working trees
// and are resolved via go.work. The replace directives stop Go from
// trying to fetch them as published modules when the workspace graph
// is reconciled.
//
// The SIP stack is vendored at railway-apps-go/third_party/mmt-studio-core/;
// from services/mcdata/ (→ services/ → track-side/ → railway-apps-go/) that is
// three ../ then third_party/.
replace (
	github.com/mmt-studio/railway-apps-go/libs/railway-common => ../../libs/railway-common
	github.com/mmt/mmt-studio-core/libs/fsm => ../../../third_party/mmt-studio-core/libs/fsm
	github.com/mmt/mmt-studio-core/libs/sip => ../../../third_party/mmt-studio-core/libs/sip
	github.com/mmt/mmt-studio-core/oam => ../../../third_party/mmt-studio-core/oam
)

require github.com/makemytechnology/mmt-mcx v0.0.0-00010101000000-000000000000

replace github.com/makemytechnology/mmt-mcx => ../../../third_party/mmt-mcx

require github.com/makemytechnology/mmt-mcx/mcxsip v0.0.0-00010101000000-000000000000

replace github.com/makemytechnology/mmt-mcx/mcxsip => ../../../third_party/mmt-mcx/mcxsip
