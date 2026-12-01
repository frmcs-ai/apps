module github.com/mmt-studio/railway-apps-go/on-board/services/atp

go 1.21

require (
	github.com/mmt-studio/railway-apps-go/libs/railway-common v0.0.0-00010101000000-000000000000
	github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common v0.0.0-00010101000000-000000000000
)

// Path walks: services/atp/ → services/ → on-board/ → railway-apps-go/
// → work/ (four ../). Track-side sits one level up from on-board/.
replace (
	github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common => ../../libs/railway-common
	github.com/mmt-studio/railway-apps-go/libs/railway-common => ../../../track-side/libs/railway-common
)
