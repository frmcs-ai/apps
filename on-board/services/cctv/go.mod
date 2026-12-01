module github.com/mmt-studio/railway-apps-go/on-board/services/cctv

go 1.21

require github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common v0.0.0-00010101000000-000000000000

replace github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common => ../../libs/railway-common

replace github.com/mmt-studio/railway-apps-go/libs/railway-common => ../../../track-side/libs/railway-common

require github.com/makemytechnology/mmt-mcx v0.0.0-00010101000000-000000000000

replace github.com/makemytechnology/mmt-mcx => ../../../third_party/mmt-mcx

require github.com/makemytechnology/mmt-mcx/mcxsip v0.0.0-00010101000000-000000000000

replace github.com/makemytechnology/mmt-mcx/mcxsip => ../../../third_party/mmt-mcx/mcxsip
