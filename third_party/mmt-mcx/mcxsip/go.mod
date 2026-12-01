module github.com/makemytechnology/mmt-mcx/mcxsip

go 1.21

require (
	github.com/makemytechnology/mmt-mcx v0.0.0-00010101000000-000000000000
	github.com/mmt/mmt-studio-core/libs/sip v0.0.0-00010101000000-000000000000
)

require (
	github.com/google/uuid v1.6.0 // indirect
	github.com/mmt/mmt-studio-core/libs/fsm v0.0.0 // indirect
	github.com/mmt/mmt-studio-core/oam v0.0.0 // indirect
)

// mmt-mcx itself is the parent directory. The SIP stack is NOT replaced
// here: mmt-mcx's own go.work pins it for standalone development and every
// consumer pins its own copy through go.work, so a replace here would
// conflict with theirs.
replace github.com/makemytechnology/mmt-mcx => ../
