// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset026

import (
	"fmt"
	"sort"
)

type Direction uint8

const (
	TrainToTrack Direction = iota
	TrackToTrain
)

func (d Direction) String() string {
	if d == TrainToTrack {
		return "train-to-track"
	}
	return "track-to-train"
}

type FieldSpec struct {
	Name string
	Bits int
}

type Schema struct {
	ID               uint8
	Name             string
	Direction        Direction
	Fields           []FieldSpec
	HasLRBG          bool
	PositionRequired bool
	RequiredPackets  []uint8
}

func f(name string, bits int) FieldSpec { return FieldSpec{Name: name, Bits: bits} }

var schemas = map[uint8]Schema{
	// SUBSET-026-8 §8.6: train to track.
	129: {129, "Validated Train Data", TrainToTrack, nil, false, true, []uint8{11}},
	130: {130, "Request for Shunting", TrainToTrack, nil, false, true, nil},
	131: {131, "Request for Supervised Manoeuvre", TrainToTrack, nil, false, true, []uint8{10}},
	132: {132, "MA Request", TrainToTrack, []FieldSpec{f("Q_MARQSTREASON", 5)}, false, true, nil},
	133: {133, "Safe consist length information for SM", TrainToTrack, nil, false, true, []uint8{10}},
	136: {136, "Train Position Report", TrainToTrack, nil, false, true, nil},
	137: {137, "Request to Shorten MA is granted", TrainToTrack, []FieldSpec{f("T_TRAIN_REF", 32)}, false, true, nil},
	138: {138, "Request to Shorten MA is rejected", TrainToTrack, []FieldSpec{f("T_TRAIN_REF", 32)}, false, true, nil},
	146: {146, "Acknowledgement", TrainToTrack, []FieldSpec{f("T_TRAIN_REF", 32)}, false, false, nil},
	147: {147, "Acknowledgement of Emergency Stop", TrainToTrack, []FieldSpec{f("NID_EM", 4), f("Q_EMERGENCYSTOP", 2)}, false, true, nil},
	149: {149, "Track Ahead Free Granted", TrainToTrack, nil, false, true, nil},
	150: {150, "End of Mission", TrainToTrack, []FieldSpec{f("Q_DESK", 1)}, false, true, nil},
	153: {153, "Radio infill request", TrainToTrack, []FieldSpec{f("NID_C", 10), f("NID_BG", 14), f("Q_INFILL", 1)}, false, true, nil},
	154: {154, "No compatible version supported", TrainToTrack, nil, false, false, nil},
	155: {155, "Initiation of a communication session", TrainToTrack, nil, false, false, nil},
	156: {156, "Termination of a communication session", TrainToTrack, nil, false, false, nil},
	157: {157, "SoM Position Report", TrainToTrack, []FieldSpec{f("Q_STATUSLRBG", 2)}, false, true, nil},
	158: {158, "Text Message Acknowledged by Driver", TrainToTrack, []FieldSpec{f("NID_TEXTMESSAGE", 8)}, false, true, nil},
	159: {159, "Session Established", TrainToTrack, nil, false, false, []uint8{2}},

	// SUBSET-026-8 §8.7: track to train.
	2:  {2, "SR Authorisation", TrackToTrain, []FieldSpec{f("Q_SCALE", 2), f("D_SR", 15)}, true, false, nil},
	3:  {3, "Movement Authority", TrackToTrain, nil, true, false, []uint8{15}},
	4:  {4, "SM Authorisation", TrackToTrain, []FieldSpec{f("T_TRAIN_REF", 32), f("Q_SCALE", 2), f("D_REF", 16), f("V_SM", 7)}, true, false, []uint8{15, 21, 27}},
	5:  {5, "SM Refused", TrackToTrain, []FieldSpec{f("T_TRAIN_REF", 32)}, true, false, nil},
	6:  {6, "Recognition of exit from TRIP mode", TrackToTrain, nil, true, false, nil},
	7:  {7, "Acknowledgment of safe consist length info for SM", TrackToTrain, []FieldSpec{f("T_TRAIN_REF", 32)}, true, false, nil},
	8:  {8, "Acknowledgement of Train Data", TrackToTrain, []FieldSpec{f("T_TRAIN_REF", 32)}, true, false, nil},
	9:  {9, "Request to Shorten MA", TrackToTrain, nil, true, false, []uint8{15}},
	15: {15, "Conditional Emergency Stop", TrackToTrain, []FieldSpec{f("NID_EM", 4), f("Q_SCALE", 2), f("D_REF", 16), f("Q_DIR", 2), f("D_EMERGENCYSTOP", 15)}, true, false, nil},
	16: {16, "Unconditional Emergency Stop", TrackToTrain, []FieldSpec{f("NID_EM", 4)}, true, false, nil},
	18: {18, "Revocation of Emergency Stop", TrackToTrain, []FieldSpec{f("NID_EM", 4)}, true, false, nil},
	24: {24, "General message", TrackToTrain, nil, true, false, nil},
	27: {27, "SH Refused", TrackToTrain, []FieldSpec{f("T_TRAIN_REF", 32)}, true, false, nil},
	28: {28, "SH Authorised", TrackToTrain, []FieldSpec{f("T_TRAIN_REF", 32)}, true, false, nil},
	32: {32, "RBC/RIU System Version", TrackToTrain, []FieldSpec{f("M_VERSION", 7)}, true, false, nil},
	33: {33, "MA with Shifted Location Reference", TrackToTrain, []FieldSpec{f("Q_SCALE", 2), f("D_REF", 16)}, true, false, []uint8{15}},
	34: {34, "Track Ahead Free Request", TrackToTrain, []FieldSpec{f("Q_SCALE", 2), f("D_REF", 16), f("Q_DIR", 2), f("D_TAFDISPLAY", 15), f("L_TAFDISPLAY", 15)}, true, false, nil},
	37: {37, "Infill MA", TrackToTrain, nil, true, false, []uint8{136, 12}},
	38: {38, "Acknowledgement of session establishment", TrackToTrain, nil, false, false, nil},
	39: {39, "Acknowledgement of termination of a communication session", TrackToTrain, nil, true, false, nil},
	40: {40, "Train Rejected", TrackToTrain, nil, true, false, nil},
	41: {41, "Train Accepted", TrackToTrain, nil, true, false, nil},
	43: {43, "SoM position report confirmed by RBC", TrackToTrain, nil, true, false, nil},
	45: {45, "Assignment of coordinate system", TrackToTrain, []FieldSpec{f("Q_ORIENTATION", 1)}, true, false, nil},
}

func SchemaFor(id uint8) (Schema, error) {
	s, ok := schemas[id]
	if !ok {
		return Schema{}, fmt.Errorf("subset026: NID_MESSAGE %d is not a Baseline 4 radio message", id)
	}
	return s, nil
}

func Schemas() []Schema {
	out := make([]Schema, 0, len(schemas))
	for _, s := range schemas {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
