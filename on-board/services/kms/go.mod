module github.com/mmt-studio/railway-apps-go/on-board/services/kms

go 1.21

require (
	github.com/mmt-studio/railway-apps-go/libs/railway-common v0.0.0-00010101000000-000000000000
	github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common v0.0.0-00010101000000-000000000000
)

replace (
	github.com/mmt-studio/railway-apps-go/libs/railway-common => ../../../track-side/libs/railway-common
	github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common => ../../libs/railway-common
)

require github.com/makemytechnology/mmt-mcx v0.0.0-00010101000000-000000000000

require golang.org/x/crypto v0.24.0 // indirect

replace github.com/makemytechnology/mmt-mcx => ../../../third_party/mmt-mcx
