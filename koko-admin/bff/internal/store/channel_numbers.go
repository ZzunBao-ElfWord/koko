package store

import (
	"context"
	"errors"
	"regexp"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

var (
	channelNumberPattern     = regexp.MustCompile(`^[1-9][0-9]{2,9}$`)
	ErrInvalidChannelNumber  = errors.New("invalid channel number or identifier")
	ErrChannelNumberConflict = errors.New("channel number already exists or its ownership or binding changed")
)

// ChannelNumber is a KOKO asset. Its number is the unique MongoDB document ID;
// the optional channel reference has no effect on channel ownership.
type ChannelNumber struct {
	Number     string `bson:"_id" json:"number"`
	OwnerID    string `bson:"owner_id" json:"-"`
	ChannelID  string `bson:"channel_id,omitempty" json:"channel_id,omitempty"`
	JoinInvite string `bson:"join_invite,omitempty" json:"-"`
}

// ChannelNumbers is the persistence layer. Callers authenticate the owner and
// check channel management permissions before binding. Issue assigns ownership
// after the caller completes issuance or settlement.
type ChannelNumbers struct {
	collection *mongo.Collection
}

func NewChannelNumbers(db *mongo.Database) ChannelNumbers {
	return ChannelNumbers{collection: db.Collection("channel_numbers")}
}

func (s ChannelNumbers) Issue(ctx context.Context, number, ownerID string) error {
	err := s.issue(ctx, number, ownerID)
	if mongo.IsDuplicateKeyError(err) {
		return ErrChannelNumberConflict
	}
	return err
}

// IssueInTransaction preserves MongoDB error labels for the transaction runner.
func (s ChannelNumbers) IssueInTransaction(ctx mongo.SessionContext, number, ownerID string) error {
	return s.issue(ctx, number, ownerID)
}

func (s ChannelNumbers) issue(ctx context.Context, number, ownerID string) error {
	if !channelNumberPattern.MatchString(number) || ownerID == "" {
		return ErrInvalidChannelNumber
	}
	_, err := s.collection.InsertOne(ctx, ChannelNumber{Number: number, OwnerID: ownerID})
	return err
}

func (s ChannelNumbers) Bind(ctx context.Context, number, ownerID, channelID string) error {
	if channelID == "" {
		return ErrInvalidChannelNumber
	}
	return s.update(ctx, number, ownerID, bson.M{"$exists": false}, bson.M{"$set": bson.M{"channel_id": channelID}})
}

func (s ChannelNumbers) Unbind(ctx context.Context, number, ownerID, channelID string) error {
	if channelID == "" {
		return ErrInvalidChannelNumber
	}
	return s.update(ctx, number, ownerID, channelID, bson.M{"$unset": bson.M{"channel_id": "", "join_invite": ""}})
}

// BindForJoining writes the channel and its invite together. A legacy binding
// to the same channel can be upgraded without first releasing the number.
func (s ChannelNumbers) BindForJoining(ctx context.Context, number, ownerID, channelID, invite string) error {
	if !channelNumberPattern.MatchString(number) || ownerID == "" || channelID == "" || invite == "" {
		return ErrInvalidChannelNumber
	}
	result, err := s.collection.UpdateOne(ctx, bson.M{
		"_id": number, "owner_id": ownerID,
		"$or": []bson.M{
			{"channel_id": bson.M{"$exists": false}},
			{"channel_id": channelID, "join_invite": bson.M{"$in": bson.A{nil, ""}}},
		},
	}, bson.M{"$set": bson.M{"channel_id": channelID, "join_invite": invite}})
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return ErrChannelNumberConflict
	}
	return nil
}

// Transfer requires a currently unbound number. The ownership check and update
// execute atomically on the same document, including during concurrent binding.
func (s ChannelNumbers) Transfer(ctx context.Context, number, ownerID, recipientID string) error {
	if recipientID == "" || ownerID == recipientID {
		return ErrInvalidChannelNumber
	}
	return s.update(ctx, number, ownerID, bson.M{"$exists": false}, bson.M{
		"$set":   bson.M{"owner_id": recipientID},
		"$unset": bson.M{"join_invite": ""},
	})
}

func (s ChannelNumbers) update(ctx context.Context, number, ownerID string, binding interface{}, update bson.M) error {
	if !channelNumberPattern.MatchString(number) || ownerID == "" {
		return ErrInvalidChannelNumber
	}
	result, err := s.collection.UpdateOne(ctx, bson.M{
		"_id": number, "owner_id": ownerID, "channel_id": binding,
	}, update)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return ErrChannelNumberConflict
	}
	return nil
}
