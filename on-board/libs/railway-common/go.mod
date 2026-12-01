module github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common

go 1.21

// The SIP stack is shared across VAS sub-app services. Path walk:
// The SIP stack is vendored at railway-apps-go/third_party/mmt-studio-core/;
// from here (libs/railway-common/ → libs/ → on-board/ → railway-apps-go/)
// that is three ../ then third_party/.
replace (
	github.com/mmt/mmt-studio-core/libs/fsm => ../../../third_party/mmt-studio-core/libs/fsm
	github.com/mmt/mmt-studio-core/libs/sip => ../../../third_party/mmt-studio-core/libs/sip
	github.com/mmt/mmt-studio-core/oam => ../../../third_party/mmt-studio-core/oam
)

replace github.com/makemytechnology/mmt-mcx => ../../../third_party/mmt-mcx

require github.com/makemytechnology/mmt-app-commons v0.0.0-00010101000000-000000000000

replace github.com/makemytechnology/mmt-app-commons => ../../../third_party/mmt-app-commons
