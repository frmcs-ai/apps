// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset026

// This catalogue is transcribed from ERA SUBSET-026-7 v4.0.0, clauses 7.4.2
// and 7.4.3. Semantic keys are made unique where the standard repeats a wire
// variable name in distinct roles (for example start/end text conditions).

type packetSchemaKey struct {
	direction Direction
	id        uint8
}

func bodyField(key string, bits int) bodyNode { return fieldNode{key: key, bits: bits} }
func fi(key string, bits int, on string, values ...uint64) bodyNode {
	return fieldNode{key: key, bits: bits, when: &condition{key: on, values: values}}
}
func fn(key string, bits int, on string, values ...uint64) bodyNode {
	return fieldNode{key: key, bits: bits, when: &condition{key: on, values: values, negate: true}}
}
func rep(key string, nodes ...bodyNode) bodyNode {
	return repeatNode{key: key, countBits: 5, body: nodes}
}
func repi(key, on string, values []uint64, nodes ...bodyNode) bodyNode {
	return repeatNode{key: key, countBits: 5, body: nodes, when: &condition{key: on, values: values}}
}
func bytesBy(key, lengthKey string) bodyNode { return dataNode{key: key, lengthKey: lengthKey} }
func rest(key string) bodyNode               { return dataNode{key: key, rest: true} }

func schemaPacket(id uint8, direction Direction, name string, media PacketMedia, nodes ...bodyNode) PacketBodySchema {
	return PacketBodySchema{ID: id, Direction: direction, Name: name, Media: media, nodes: nodes}
}
func specialPacket(id uint8, direction Direction, name string, media PacketMedia, bits int, nodes ...bodyNode) PacketBodySchema {
	return PacketBodySchema{ID: id, Direction: direction, Name: name, Media: media, nodes: nodes, specialBits: bits}
}

var packetSchemas = func() map[packetSchemaKey]PacketBodySchema {
	schemas := []PacketBodySchema{
		specialPacket(0, TrackToTrain, "Virtual Balise Cover marker", MediaBalise, 14, bodyField("NID_VBCMK", 6)),
		schemaPacket(2, TrackToTrain, "System Version order", MediaBalise, bodyField("M_VERSION", 7)),
		schemaPacket(3, TrackToTrain, "National Values", MediaBalise|MediaRBC,
			bodyField("Q_SCALE", 2), bodyField("D_VALIDNV", 15), bodyField("NID_C", 10), rep("additionalCountries", bodyField("NID_C", 10)),
			bodyField("V_NVSHUNT", 7), bodyField("V_NVSTFF", 7), bodyField("V_NVONSIGHT", 7), bodyField("V_NVLIMSUPERV", 7),
			bodyField("V_NVUNFIT", 7), bodyField("V_NVREL", 7), bodyField("D_NVROLL", 15), bodyField("Q_NVSBTSMPERM", 1),
			bodyField("Q_NVEMRRLS", 1), bodyField("Q_NVGUIPERM", 1), bodyField("Q_NVSBFBPERM", 1), bodyField("Q_NVINHSMICPERM", 1),
			bodyField("V_NVALLOWOVTRP", 7), bodyField("V_NVSUPOVTRP", 7), bodyField("D_NVOVTRP", 15), bodyField("T_NVOVTRP", 8),
			bodyField("D_NVPOTRP", 15), bodyField("M_NVCONTACT", 2), bodyField("T_NVCONTACT", 8), bodyField("M_NVDERUN", 1),
			bodyField("D_NVSTFF", 15), bodyField("Q_NVDRIVER_ADHES", 1), bodyField("A_NVMAXREDADH1", 6),
			bodyField("A_NVMAXREDADH2", 6), bodyField("A_NVMAXREDADH3", 6), bodyField("Q_NVLOCACC", 6),
			bodyField("M_NVAVADH", 5), bodyField("M_NVEBCL", 4), bodyField("Q_NVKINT", 1),
			fi("Q_NVKVINTSET", 2, "Q_NVKINT", 1), fi("A_NVP12", 6, "Q_NVKVINTSET", 1),
			fi("A_NVP23", 6, "Q_NVKVINTSET", 1), fi("V_NVKVINT", 7, "Q_NVKINT", 1),
			fi("M_NVKVINT_LOW", 7, "Q_NVKINT", 1), fi("M_NVKVINT_HIGH", 7, "Q_NVKVINTSET", 1),
			repi("speedIntervals", "Q_NVKINT", []uint64{1}, bodyField("V_NVKVINT", 7), bodyField("M_NVKVINT_LOW", 7), fi("M_NVKVINT_HIGH", 7, "Q_NVKVINTSET", 1)),
			repi("additionalKSets", "Q_NVKINT", []uint64{1},
				bodyField("Q_NVKVINTSET", 2), fi("A_NVP12", 6, "Q_NVKVINTSET", 1), fi("A_NVP23", 6, "Q_NVKVINTSET", 1),
				bodyField("V_NVKVINT", 7), bodyField("M_NVKVINT_LOW", 7), fi("M_NVKVINT_HIGH", 7, "Q_NVKVINTSET", 1),
				rep("speedIntervals", bodyField("V_NVKVINT", 7), bodyField("M_NVKVINT_LOW", 7), fi("M_NVKVINT_HIGH", 7, "Q_NVKVINTSET", 1))),
			bodyField("L_NVKRINT", 5), bodyField("M_NVKRINT", 5), rep("brakeIntervals", bodyField("L_NVKRINT", 5), bodyField("M_NVKRINT", 5)), bodyField("M_NVKTINT", 5)),
		schemaPacket(5, TrackToTrain, "Linking", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("D_LINK", 15), bodyField("Q_NEWCOUNTRY", 1), fi("NID_C", 10, "Q_NEWCOUNTRY", 1),
			bodyField("NID_BG", 14), bodyField("Q_LINKORIENTATION", 1), bodyField("Q_LINKREACTION", 2), bodyField("Q_LOCACC", 6),
			rep("links", bodyField("D_LINK", 15), bodyField("Q_NEWCOUNTRY", 1), fi("NID_C", 10, "Q_NEWCOUNTRY", 1),
				bodyField("NID_BG", 14), bodyField("Q_LINKORIENTATION", 1), bodyField("Q_LINKREACTION", 2), bodyField("Q_LOCACC", 6))),
		schemaPacket(6, TrackToTrain, "Virtual Balise Cover order", MediaBalise,
			bodyField("Q_VBCO", 1), bodyField("NID_VBCMK", 6), bodyField("NID_C", 10), fi("T_VBC", 8, "Q_VBCO", 1)),
		schemaPacket(12, TrackToTrain, "Level 1 Movement Authority", MediaBalise|MediaLoop|MediaRIU,
			bodyField("Q_SCALE", 2), bodyField("V_MAIN", 7), bodyField("V_EMA", 7), bodyField("T_EMA", 10),
			rep("sections", bodyField("L_SECTION", 15), bodyField("Q_SECTIONTIMER", 1), fi("T_SECTIONTIMER", 10, "Q_SECTIONTIMER", 1), fi("D_SECTIONTIMERSTOPLOC", 15, "Q_SECTIONTIMER", 1)),
			bodyField("L_ENDSECTION", 15), bodyField("Q_SECTIONTIMER", 1), fi("T_SECTIONTIMER", 10, "Q_SECTIONTIMER", 1), fi("D_SECTIONTIMERSTOPLOC", 15, "Q_SECTIONTIMER", 1),
			bodyField("Q_ENDTIMER", 1), fi("T_ENDTIMER", 10, "Q_ENDTIMER", 1), fi("D_ENDTIMERSTARTLOC", 15, "Q_ENDTIMER", 1),
			bodyField("Q_DANGERPOINT", 1), fi("D_DP", 15, "Q_DANGERPOINT", 1), fi("V_RELEASEDP", 7, "Q_DANGERPOINT", 1),
			bodyField("Q_OVERLAP", 1), fi("D_STARTOL", 15, "Q_OVERLAP", 1), fi("T_OL", 10, "Q_OVERLAP", 1), fi("D_OL", 15, "Q_OVERLAP", 1), fi("V_RELEASEOL", 7, "Q_OVERLAP", 1)),
		schemaPacket(13, TrackToTrain, "Staff Responsible distance information from loop", MediaLoop,
			bodyField("Q_SCALE", 2), bodyField("Q_NEWCOUNTRY_MAIN", 1), fi("NID_C_MAIN", 10, "Q_NEWCOUNTRY_MAIN", 1), bodyField("NID_BG_MAIN", 14),
			bodyField("Q_NEWCOUNTRY_REF", 1), fi("NID_C_REF", 10, "Q_NEWCOUNTRY_REF", 1), bodyField("NID_BG_REF", 14), bodyField("D_SR", 15),
			rep("references", bodyField("Q_NEWCOUNTRY", 1), fi("NID_C", 10, "Q_NEWCOUNTRY", 1), bodyField("NID_BG", 14), bodyField("D_SR", 15))),
		schemaPacket(15, TrackToTrain, "Level 2 Movement Authority", MediaRBC,
			bodyField("Q_SCALE", 2), bodyField("V_EMA", 7), bodyField("T_EMA", 10),
			rep("sections", bodyField("L_SECTION", 15), bodyField("Q_SECTIONTIMER", 1), fi("T_SECTIONTIMER", 10, "Q_SECTIONTIMER", 1), fi("D_SECTIONTIMERSTOPLOC", 15, "Q_SECTIONTIMER", 1)),
			bodyField("L_ENDSECTION", 15), bodyField("Q_SECTIONTIMER", 1), fi("T_SECTIONTIMER", 10, "Q_SECTIONTIMER", 1), fi("D_SECTIONTIMERSTOPLOC", 15, "Q_SECTIONTIMER", 1),
			bodyField("Q_ENDTIMER", 1), fi("T_ENDTIMER", 10, "Q_ENDTIMER", 1), fi("D_ENDTIMERSTARTLOC", 15, "Q_ENDTIMER", 1),
			bodyField("Q_DANGERPOINT", 1), fi("D_DP", 15, "Q_DANGERPOINT", 1), fi("V_RELEASEDP", 7, "Q_DANGERPOINT", 1),
			bodyField("Q_OVERLAP", 1), fi("D_STARTOL", 15, "Q_OVERLAP", 1), fi("T_OL", 10, "Q_OVERLAP", 1), fi("D_OL", 15, "Q_OVERLAP", 1), fi("V_RELEASEOL", 7, "Q_OVERLAP", 1)),
		schemaPacket(16, TrackToTrain, "Repositioning Information", MediaBalise, bodyField("Q_SCALE", 2), bodyField("L_SECTION", 15)),
		schemaPacket(21, TrackToTrain, "Gradient Profile", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("D_GRADIENT", 15), bodyField("Q_GDIR", 1), bodyField("G_A", 8),
			rep("gradients", bodyField("D_GRADIENT", 15), bodyField("Q_GDIR", 1), bodyField("G_A", 8))),
		schemaPacket(27, TrackToTrain, "International Static Speed Profile", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("D_STATIC", 15), bodyField("V_STATIC", 7), bodyField("Q_FRONT", 1),
			rep("differentials", bodyField("Q_DIFF", 2), fi("NC_CDDIFF", 4, "Q_DIFF", 0), fi("NC_DIFF", 4, "Q_DIFF", 1, 2), bodyField("V_DIFF", 7)),
			rep("profiles", bodyField("D_STATIC", 15), bodyField("V_STATIC", 7), bodyField("Q_FRONT", 1),
				rep("differentials", bodyField("Q_DIFF", 2), fi("NC_CDDIFF", 4, "Q_DIFF", 0), fi("NC_DIFF", 4, "Q_DIFF", 1, 2), bodyField("V_DIFF", 7)))),
		schemaPacket(31, TrackToTrain, "RBC transition order (FRMCS)", MediaBalise|MediaRBC,
			bodyField("Q_SCALE", 2), bodyField("D_RBCTR", 15), bodyField("NID_C", 10), bodyField("NID_RBC", 14), bodyField("Q_SLEEPSESSION", 1)),
		schemaPacket(32, TrackToTrain, "Session Management (FRMCS)", MediaBalise|MediaRBC,
			bodyField("Q_RBC", 1), bodyField("NID_C", 10), bodyField("NID_RBC", 14), bodyField("Q_SLEEPSESSION", 1)),
		schemaPacket(39, TrackToTrain, "Track Condition Change of traction system", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("D_TRACTION", 15), bodyField("M_VOLTAGE", 4), fn("NID_CTRACTION", 10, "M_VOLTAGE", 0)),
		schemaPacket(40, TrackToTrain, "Track Condition Change of allowed current consumption", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("D_CURRENT", 15), bodyField("M_CURRENT", 10)),
		schemaPacket(41, TrackToTrain, "Level Transition Order", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("D_LEVELTR", 15), bodyField("M_LEVELTR", 3), fi("NID_NTC", 8, "M_LEVELTR", 1), bodyField("L_ACKLEVELTR", 15),
			rep("levels", bodyField("M_LEVELTR", 3), fi("NID_NTC", 8, "M_LEVELTR", 1), bodyField("L_ACKLEVELTR", 15))),
		schemaPacket(42, TrackToTrain, "Session Management (GSM-R)", MediaBalise|MediaRBC,
			bodyField("Q_RBC", 1), bodyField("NID_C", 10), bodyField("NID_RBC", 14), bodyField("NID_RADIO", 64), bodyField("Q_SLEEPSESSION", 1)),
		schemaPacket(44, TrackToTrain, "Application data outside ETCS", MediaAny,
			bodyField("NID_XUSER", 9), fi("NID_NTC", 8, "NID_XUSER", 102), rest("applicationData")),
		schemaPacket(45, TrackToTrain, "Radio Network transition order", MediaBalise|MediaRBC|MediaRIU,
			bodyField("Q_NETWORKTYPE", 2), fi("NID_MN", 24, "Q_NETWORKTYPE", 1, 2)),
		schemaPacket(46, TrackToTrain, "Conditional Level Transition Order", MediaBalise,
			bodyField("M_LEVELTR", 3), fi("NID_NTC", 8, "M_LEVELTR", 1),
			rep("levels", bodyField("M_LEVELTR", 3), fi("NID_NTC", 8, "M_LEVELTR", 1))),
		schemaPacket(49, TrackToTrain, "List of Balise Groups for SH Area", MediaAny,
			rep("baliseGroups", bodyField("Q_NEWCOUNTRY", 1), fi("NID_C", 10, "Q_NEWCOUNTRY", 1), bodyField("NID_BG", 14))),
		schemaPacket(51, TrackToTrain, "Axle Load Speed Profile", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("Q_TRACKINIT", 1), fi("D_TRACKINIT", 15, "Q_TRACKINIT", 1), fi("D_AXLELOAD", 15, "Q_TRACKINIT", 0),
			fi("L_AXLELOAD", 15, "Q_TRACKINIT", 0), fi("Q_FRONT", 1, "Q_TRACKINIT", 0),
			repi("categories", "Q_TRACKINIT", []uint64{0}, bodyField("M_AXLELOADCAT", 7), bodyField("V_AXLELOAD", 7)),
			repi("profiles", "Q_TRACKINIT", []uint64{0}, bodyField("D_AXLELOAD", 15), bodyField("L_AXLELOAD", 15), bodyField("Q_FRONT", 1), rep("categories", bodyField("M_AXLELOADCAT", 7), bodyField("V_AXLELOAD", 7)))),
		schemaPacket(52, TrackToTrain, "Permitted Braking Distance Information", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("Q_TRACKINIT", 1), fi("D_TRACKINIT", 15, "Q_TRACKINIT", 1), fi("D_PBD", 15, "Q_TRACKINIT", 0),
			fi("Q_GDIR", 1, "Q_TRACKINIT", 0), fi("G_PBDSR", 8, "Q_TRACKINIT", 0), fi("Q_PBDSR", 1, "Q_TRACKINIT", 0),
			fi("D_PBDSR", 15, "Q_TRACKINIT", 0), fi("L_PBDSR", 15, "Q_TRACKINIT", 0),
			repi("profiles", "Q_TRACKINIT", []uint64{0}, bodyField("D_PBD", 15), bodyField("Q_GDIR", 1), bodyField("G_PBDSR", 8), bodyField("Q_PBDSR", 1), bodyField("D_PBDSR", 15), bodyField("L_PBDSR", 15))),
		schemaPacket(57, TrackToTrain, "Movement Authority Request Parameters", MediaRBC, bodyField("T_MAR", 8), bodyField("T_TIMEOUTRQST", 10), bodyField("T_CYCRQST", 8)),
		schemaPacket(58, TrackToTrain, "Position Report Parameters", MediaRBC,
			bodyField("Q_SCALE", 2), bodyField("T_CYCLOC", 8), bodyField("D_CYCLOC", 15), bodyField("M_LOC", 3), rep("locations", bodyField("D_LOC", 15), bodyField("Q_LGTLOC", 1))),
		schemaPacket(63, TrackToTrain, "List of Balise Groups in SR Authority", MediaRBC,
			rep("baliseGroups", bodyField("Q_NEWCOUNTRY", 1), fi("NID_C", 10, "Q_NEWCOUNTRY", 1), bodyField("NID_BG", 14))),
		schemaPacket(64, TrackToTrain, "Inhibition of revocable TSRs from balises in level 2", MediaRBC),
		schemaPacket(65, TrackToTrain, "Temporary Speed Restriction", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("NID_TSR", 8), bodyField("D_TSR", 15), bodyField("L_TSR", 15), bodyField("Q_FRONT", 1), bodyField("V_TSR", 7)),
		schemaPacket(66, TrackToTrain, "Temporary Speed Restriction Revocation", MediaBalise|MediaRBC, bodyField("NID_TSR", 8)),
		schemaPacket(67, TrackToTrain, "Track Condition Big Metal Masses", MediaBalise|MediaRBC,
			bodyField("Q_SCALE", 2), bodyField("D_TRACKCOND", 15), bodyField("L_TRACKCOND", 15), rep("conditions", bodyField("D_TRACKCOND", 15), bodyField("L_TRACKCOND", 15))),
		schemaPacket(68, TrackToTrain, "Track Condition", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("Q_TRACKINIT", 1), fi("D_TRACKINIT", 15, "Q_TRACKINIT", 1), fi("D_TRACKCOND", 15, "Q_TRACKINIT", 0),
			fi("L_TRACKCOND", 15, "Q_TRACKINIT", 0), fi("M_TRACKCOND", 4, "Q_TRACKINIT", 0),
			repi("conditions", "Q_TRACKINIT", []uint64{0}, bodyField("D_TRACKCOND", 15), bodyField("L_TRACKCOND", 15), bodyField("M_TRACKCOND", 4))),
		schemaPacket(69, TrackToTrain, "Track Condition Station Platforms", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("Q_TRACKINIT", 1), fi("D_TRACKINIT", 15, "Q_TRACKINIT", 1), fi("D_TRACKCOND", 15, "Q_TRACKINIT", 0),
			fi("L_TRACKCOND", 15, "Q_TRACKINIT", 0), fi("M_PLATFORM", 4, "Q_TRACKINIT", 0), fi("Q_PLATFORM", 2, "Q_TRACKINIT", 0),
			repi("platforms", "Q_TRACKINIT", []uint64{0}, bodyField("D_TRACKCOND", 15), bodyField("L_TRACKCOND", 15), bodyField("M_PLATFORM", 4), bodyField("Q_PLATFORM", 2))),
		schemaPacket(70, TrackToTrain, "Route Suitability Data", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("Q_TRACKINIT", 1), fi("D_TRACKINIT", 15, "Q_TRACKINIT", 1), fi("D_SUITABILITY", 15, "Q_TRACKINIT", 0),
			fi("Q_SUITABILITY", 2, "Q_TRACKINIT", 0), fi("M_LINEGAUGE", 8, "Q_SUITABILITY", 0), fi("M_LINEAXLELOADCAT", 16, "Q_SUITABILITY", 1),
			fi("M_VOLTAGE", 4, "Q_SUITABILITY", 2), fn("NID_CTRACTION", 10, "M_VOLTAGE", 0),
			repi("suitability", "Q_TRACKINIT", []uint64{0}, bodyField("D_SUITABILITY", 15), bodyField("Q_SUITABILITY", 2),
				fi("M_LINEGAUGE", 8, "Q_SUITABILITY", 0), fi("M_LINEAXLELOADCAT", 16, "Q_SUITABILITY", 1), fi("M_VOLTAGE", 4, "Q_SUITABILITY", 2), fn("NID_CTRACTION", 10, "M_VOLTAGE", 0))),
		schemaPacket(71, TrackToTrain, "Adhesion factor", MediaAny, bodyField("Q_SCALE", 2), bodyField("D_ADHESION", 15), bodyField("L_ADHESION", 15), bodyField("M_ADHESION", 1)),
		schemaPacket(73, TrackToTrain, "Plain text message", MediaBalise|MediaRBC,
			bodyField("Q_SCALE", 2), bodyField("Q_TEXTCLASS", 2), bodyField("Q_TEXTDISPLAY", 1), bodyField("D_TEXTDISPLAY", 15), bodyField("M_MODETEXTDISPLAY_START", 4),
			bodyField("M_LEVELTEXTDISPLAY_START", 3), fi("NID_NTC_START", 8, "M_LEVELTEXTDISPLAY_START", 1), bodyField("L_TEXTDISPLAY", 15), bodyField("T_TEXTDISPLAY", 10),
			bodyField("M_MODETEXTDISPLAY_END", 4), bodyField("M_LEVELTEXTDISPLAY_END", 3), fi("NID_NTC_END", 8, "M_LEVELTEXTDISPLAY_END", 1),
			bodyField("Q_TEXTCONFIRM", 2), fn("Q_CONFTEXTDISPLAY", 1, "Q_TEXTCONFIRM", 0), fn("Q_TEXTREPORT", 1, "Q_TEXTCONFIRM", 0),
			fi("NID_TEXTMESSAGE", 8, "Q_TEXTREPORT", 1), fi("NID_C", 10, "Q_TEXTREPORT", 1), fi("NID_RBC", 14, "Q_TEXTREPORT", 1),
			bodyField("L_TEXT", 8), bytesBy("X_TEXT", "L_TEXT")),
		schemaPacket(74, TrackToTrain, "Fixed text message", MediaBalise|MediaRBC,
			bodyField("Q_SCALE", 2), bodyField("Q_TEXTCLASS", 2), bodyField("Q_TEXTDISPLAY", 1), bodyField("D_TEXTDISPLAY", 15), bodyField("M_MODETEXTDISPLAY_START", 4),
			bodyField("M_LEVELTEXTDISPLAY_START", 3), fi("NID_NTC_START", 8, "M_LEVELTEXTDISPLAY_START", 1), bodyField("L_TEXTDISPLAY", 15), bodyField("T_TEXTDISPLAY", 10),
			bodyField("M_MODETEXTDISPLAY_END", 4), bodyField("M_LEVELTEXTDISPLAY_END", 3), fi("NID_NTC_END", 8, "M_LEVELTEXTDISPLAY_END", 1),
			bodyField("Q_TEXTCONFIRM", 2), fn("Q_CONFTEXTDISPLAY", 1, "Q_TEXTCONFIRM", 0), fn("Q_TEXTREPORT", 1, "Q_TEXTCONFIRM", 0),
			fi("NID_TEXTMESSAGE", 8, "Q_TEXTREPORT", 1), fi("NID_C", 10, "Q_TEXTREPORT", 1), fi("NID_RBC", 14, "Q_TEXTREPORT", 1), bodyField("Q_TEXT", 8)),
		schemaPacket(79, TrackToTrain, "Geographical Position Information", MediaBalise|MediaRBC,
			bodyField("Q_SCALE", 2), bodyField("Q_NEWCOUNTRY", 1), fi("NID_C", 10, "Q_NEWCOUNTRY", 1), bodyField("NID_BG", 14), bodyField("D_POSOFF", 15), bodyField("Q_MPOSITION", 1), bodyField("M_POSITION", 24),
			rep("positions", bodyField("Q_NEWCOUNTRY", 1), fi("NID_C", 10, "Q_NEWCOUNTRY", 1), bodyField("NID_BG", 14), bodyField("D_POSOFF", 15), bodyField("Q_MPOSITION", 1), bodyField("M_POSITION", 24))),
		schemaPacket(80, TrackToTrain, "Mode profile", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("D_MAMODE", 15), bodyField("M_MAMODE", 2), bodyField("V_MAMODE", 7), bodyField("L_MAMODE", 15), bodyField("L_ACKMAMODE", 15), bodyField("Q_MAMODE", 1),
			rep("modes", bodyField("D_MAMODE", 15), bodyField("M_MAMODE", 2), bodyField("V_MAMODE", 7), bodyField("L_MAMODE", 15), bodyField("L_ACKMAMODE", 15), bodyField("Q_MAMODE", 1))),
		schemaPacket(88, TrackToTrain, "Level Crossing information", MediaAny,
			bodyField("Q_SCALE", 2), bodyField("NID_LX", 8), bodyField("D_LX", 15), bodyField("L_LX", 15), bodyField("Q_LXSTATUS", 1), fi("V_LX", 7, "Q_LXSTATUS", 1), fi("Q_STOPLX", 1, "Q_LXSTATUS", 1), fi("L_STOPLX", 15, "Q_STOPLX", 1)),
		schemaPacket(90, TrackToTrain, "Track Ahead Free up to level 2 transition", MediaBalise,
			bodyField("Q_NEWCOUNTRY", 1), fi("NID_C", 10, "Q_NEWCOUNTRY", 1), bodyField("NID_BG", 14)),
		schemaPacket(131, TrackToTrain, "RBC transition order (GSM-R)", MediaBalise|MediaRBC,
			bodyField("Q_SCALE", 2), bodyField("D_RBCTR", 15), bodyField("NID_C", 10), bodyField("NID_RBC", 14), bodyField("NID_RADIO", 64), bodyField("Q_SLEEPSESSION", 1)),
		schemaPacket(132, TrackToTrain, "Danger for Shunting information", MediaBalise, bodyField("Q_ASPECT", 1)),
		schemaPacket(133, TrackToTrain, "Radio infill area information", MediaBalise,
			bodyField("Q_SCALE", 2), bodyField("Q_RIU", 1), bodyField("NID_C_RIU", 10), bodyField("NID_RIU", 14), bodyField("NID_RADIO", 64), bodyField("D_INFILL", 15), bodyField("NID_C_BG", 10), bodyField("NID_BG", 14)),
		schemaPacket(134, TrackToTrain, "EOLM Packet", MediaBalise,
			bodyField("Q_SCALE", 2), bodyField("NID_LOOP", 14), bodyField("D_LOOP", 15), bodyField("L_LOOP", 15), bodyField("Q_LOOPDIR", 1), bodyField("Q_SSCODE", 4)),
		schemaPacket(135, TrackToTrain, "Stop Shunting on desk opening", MediaBalise),
		schemaPacket(136, TrackToTrain, "Infill location reference", MediaBalise|MediaLoop|MediaRIU,
			bodyField("Q_NEWCOUNTRY", 1), fi("NID_C", 10, "Q_NEWCOUNTRY", 1), bodyField("NID_BG", 14)),
		schemaPacket(137, TrackToTrain, "Stop if in Staff Responsible", MediaBalise, bodyField("Q_SRSTOP", 1)),
		schemaPacket(138, TrackToTrain, "Reversing area information", MediaAny, bodyField("Q_SCALE", 2), bodyField("D_STARTREVERSE", 15), bodyField("L_REVERSEAREA", 15)),
		schemaPacket(139, TrackToTrain, "Reversing supervision information", MediaAny, bodyField("Q_SCALE", 2), bodyField("D_REVERSE", 15), bodyField("V_REVERSE", 7)),
		schemaPacket(140, TrackToTrain, "Train running number from RBC", MediaRBC, bodyField("NID_OPERATIONAL", 32)),
		schemaPacket(141, TrackToTrain, "Default Gradient for TSR", MediaBalise, bodyField("Q_GDIR", 1), bodyField("G_TSR", 8)),
		schemaPacket(143, TrackToTrain, "Session Management with neighbouring RIU", MediaRIU,
			bodyField("Q_RIU", 1), bodyField("NID_C", 10), bodyField("NID_RIU", 14), bodyField("NID_RADIO", 64)),
		schemaPacket(145, TrackToTrain, "Inhibition of balise group consistency reaction", MediaBalise),
		schemaPacket(180, TrackToTrain, "LSSMA display toggle order", MediaAny, bodyField("Q_LSSMA", 1), fi("T_LSSMA", 8, "Q_LSSMA", 1)),
		schemaPacket(181, TrackToTrain, "Generic LS function marker", MediaBalise),
		schemaPacket(254, TrackToTrain, "Default balise, loop or RIU information", MediaBalise|MediaLoop|MediaRIU),
		specialPacket(255, TrackToTrain, "End of Information", MediaBalise|MediaLoop, 8),

		schemaPacket(0, TrainToTrack, "Position Report", MediaRBC|MediaRIU,
			bodyField("Q_SCALE", 2), bodyField("NID_LRBG", 24), bodyField("D_LRBG", 15), bodyField("Q_DIRLRBG", 2), bodyField("Q_DLRBG", 2), bodyField("L_DOUBTOVER", 15), bodyField("L_DOUBTUNDER", 15),
			bodyField("Q_INTEGRITY", 2), fi("L_TRAININT", 15, "Q_INTEGRITY", 1, 2), bodyField("V_TRAIN", 7), bodyField("Q_DIRTRAIN", 2), bodyField("M_MODE", 5), bodyField("M_LEVEL", 3), fi("NID_NTC", 8, "M_LEVEL", 1)),
		schemaPacket(1, TrainToTrack, "Position Report based on two balise groups", MediaRBC|MediaRIU,
			bodyField("Q_SCALE", 2), bodyField("NID_LRBG", 24), bodyField("NID_PRVLRBG", 24), bodyField("D_LRBG", 15), bodyField("Q_DIRLRBG", 2), bodyField("Q_DLRBG", 2),
			bodyField("L_DOUBTOVER", 15), bodyField("L_DOUBTUNDER", 15), bodyField("Q_INTEGRITY", 2), fi("L_TRAININT", 15, "Q_INTEGRITY", 1, 2),
			bodyField("V_TRAIN", 7), bodyField("Q_DIRTRAIN", 2), bodyField("M_MODE", 5), bodyField("M_LEVEL", 3), fi("NID_NTC", 8, "M_LEVEL", 1)),
		schemaPacket(2, TrainToTrack, "Onboard supported system versions", MediaRBC|MediaRIU,
			bodyField("M_VERSION", 7), rep("versions", bodyField("M_VERSION", 7))),
		schemaPacket(4, TrainToTrack, "Error reporting", MediaRBC, bodyField("M_ERROR", 8)),
		schemaPacket(5, TrainToTrack, "Train running number", MediaRBC, bodyField("NID_OPERATIONAL", 32)),
		schemaPacket(9, TrainToTrack, "Level 2 transition information", MediaRBC, bodyField("NID_LTRBG", 24)),
		schemaPacket(10, TrainToTrack, "Safe consist length information for SM", MediaRBC,
			bodyField("Q_SAFECONSISTLENGTH", 1), fi("L_CONSISTFRONTENGINENOM", 12, "Q_SAFECONSISTLENGTH", 1),
			fi("L_CONSISTFRONTENGINEMIN", 12, "Q_SAFECONSISTLENGTH", 1), fi("L_CONSISTFRONTENGINEMAX", 12, "Q_SAFECONSISTLENGTH", 1),
			fi("L_CONSISTREARENGINENOM", 12, "Q_SAFECONSISTLENGTH", 1), fi("L_CONSISTREARENGINEMIN", 12, "Q_SAFECONSISTLENGTH", 1), fi("L_CONSISTREARENGINEMAX", 12, "Q_SAFECONSISTLENGTH", 1)),
		schemaPacket(11, TrainToTrack, "Validated train data", MediaRBC,
			bodyField("NC_CDTRAIN", 4), bodyField("NC_TRAIN", 15), bodyField("L_TRAIN", 12), bodyField("V_MAXTRAIN", 7), bodyField("M_LOADINGGAUGE", 8), bodyField("M_AXLELOADCAT", 7), bodyField("M_AIRTIGHT", 2), bodyField("N_AXLE", 10),
			rep("tractionSystems", bodyField("M_VOLTAGE", 4), fn("NID_CTRACTION", 10, "M_VOLTAGE", 0)), rep("nationalSystems", bodyField("NID_NTC", 8))),
		schemaPacket(12, TrainToTrack, "Default train data for SM", MediaRBC,
			bodyField("NC_CDTRAIN", 4), bodyField("NC_TRAIN", 15), bodyField("V_MAXTRAIN", 7), bodyField("M_LOADINGGAUGE", 8), bodyField("M_AXLELOADCAT", 7), bodyField("M_AIRTIGHT", 2), bodyField("N_AXLE", 10),
			rep("tractionSystems", bodyField("M_VOLTAGE", 4), fn("NID_CTRACTION", 10, "M_VOLTAGE", 0))),
		schemaPacket(44, TrainToTrack, "Application data outside ETCS", MediaRBC|MediaRIU, bodyField("NID_XUSER", 9), rest("applicationData")),
	}
	out := make(map[packetSchemaKey]PacketBodySchema, len(schemas))
	for _, schema := range schemas {
		key := packetSchemaKey{direction: schema.Direction, id: schema.ID}
		if _, exists := out[key]; exists {
			panic("duplicate SUBSET-026 packet schema")
		}
		out[key] = schema
	}
	return out
}()
