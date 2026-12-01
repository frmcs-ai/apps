module github.com/mmt-studio/railway-apps-go/on-board/services/tcms

go 1.21

require (
	github.com/mmt-studio/railway-apps-go/libs/railway-common v0.0.0-00010101000000-000000000000
	github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common v0.0.0-00010101000000-000000000000
)

replace (
	github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common => ../../libs/railway-common
	github.com/mmt-studio/railway-apps-go/libs/railway-common => ../../../track-side/libs/railway-common
)
