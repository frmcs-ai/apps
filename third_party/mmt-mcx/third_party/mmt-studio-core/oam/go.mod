// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Vendored subset of github.com/mmt/mmt-studio-core/oam — ONLY the
// `logger` package, which the vendored SIP stack imports. The full
// upstream oam module pulls in db/sqlite (modernc) and a dozen indirect
// deps for its pm/fm/platform packages; logger itself is stdlib-only,
// so this trimmed module drops all of that. See
// third_party/mmt-studio-core/README.md for the vendoring rationale.
module github.com/mmt/mmt-studio-core/oam

go 1.21
