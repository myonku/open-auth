package profile

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"open-auth/internal/imageasset"
)

type Avatars struct{ collection *mongo.Collection }

func NewAvatars(db *mongo.Database) *Avatars {
	return &Avatars{collection: db.Collection("avatar_blob")}
}

type avatar struct {
	ID               bson.Binary `bson:"_id"`
	Account          bson.Binary `bson:"account_id"`
	Dataset          bson.Binary `bson:"dataset_id"`
	imageasset.Image `bson:",inline"`
	Created          time.Time `bson:"created_at"`
}

func binaryID(id uuid.UUID) bson.Binary { return bson.Binary{Subtype: 4, Data: id[:]} }

var errAvatarOwnership = errors.New("avatar storage ownership could not be verified")

func (a *Avatars) dataset(ctx context.Context, db *sql.DB) (bson.Binary, error) {
	var dataset uuid.UUID
	if err := db.QueryRowContext(ctx, "SELECT dataset_id FROM avatar_storage_owner WHERE singleton=1").Scan(&dataset); err != nil || dataset == uuid.Nil {
		return bson.Binary{}, errAvatarOwnership
	}
	var owner struct {
		Dataset bson.Binary `bson:"dataset_id"`
	}
	err := a.collection.Database().Collection("avatar_storage_owner").FindOne(ctx, bson.D{{Key: "_id", Value: "mysql"}}).Decode(&owner)
	if err != nil || owner.Dataset.Subtype != 4 || !bytes.Equal(owner.Dataset.Data, dataset[:]) {
		return bson.Binary{}, errAvatarOwnership
	}
	return owner.Dataset, nil
}

func (a *Avatars) write(ctx context.Context, db *sql.DB, id, account uuid.UUID, img imageasset.Image) error {
	if a == nil {
		return errors.New("avatar storage unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()
	dataset, err := a.dataset(ctx, db)
	if err != nil {
		return err
	}
	_, err = a.collection.InsertOne(ctx, avatar{ID: binaryID(id), Account: binaryID(account), Dataset: dataset, Image: img, Created: time.Now().UTC()})
	return err
}

func (a *Avatars) read(ctx context.Context, id, account uuid.UUID) (imageasset.Image, string) {
	var blob avatar
	if a == nil {
		return blob.Image, "unavailable"
	}
	ctx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	err := a.collection.FindOne(ctx, bson.D{{Key: "_id", Value: binaryID(id)}, {Key: "account_id", Value: binaryID(account)}}).Decode(&blob)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return blob.Image, "missing"
	}
	if err != nil {
		return blob.Image, "unavailable"
	}
	return blob.Image, "available"
}

// Reap waits well beyond any live upload, and rechecks the authoritative pointer before deleting.
func (a *Avatars) Reap(ctx context.Context, db *sql.DB) error {
	if a == nil {
		return nil
	}
	dataset, err := a.dataset(ctx, db)
	if err != nil {
		return err
	}
	age := time.Now().UTC().Add(-24 * time.Hour)
	// Walk by creation time and ID within a pass so live blobs cannot block later orphan cleanup.
	var createdAfter time.Time
	var idAfter bson.Binary
	for {
		filter := bson.D{{Key: "dataset_id", Value: dataset}, {Key: "created_at", Value: bson.D{{Key: "$lt", Value: age}}}}
		if !createdAfter.IsZero() {
			filter = append(filter, bson.E{Key: "$or", Value: bson.A{
				bson.D{{Key: "created_at", Value: bson.D{{Key: "$gt", Value: createdAfter}}}},
				bson.D{{Key: "created_at", Value: createdAfter}, {Key: "_id", Value: bson.D{{Key: "$gt", Value: idAfter}}}},
			}})
		}
		rows, err := a.collection.Find(ctx, filter, options.Find().SetLimit(100).SetSort(bson.D{{Key: "created_at", Value: 1}, {Key: "_id", Value: 1}}).
			SetProjection(bson.D{{Key: "_id", Value: 1}, {Key: "created_at", Value: 1}}))
		if err != nil {
			return err
		}
		var candidates []struct {
			ID      bson.Binary `bson:"_id"`
			Created time.Time   `bson:"created_at"`
		}
		if err := rows.All(ctx, &candidates); err != nil {
			return err
		}
		for _, blob := range candidates {
			var live bool
			if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM avatar WHERE blob_id=?)", blob.ID.Data).Scan(&live); err != nil {
				return err
			}
			if !live {
				if _, err := a.collection.DeleteOne(ctx, bson.D{{Key: "_id", Value: blob.ID}, {Key: "dataset_id", Value: dataset}}); err != nil {
					return err
				}
			}
			createdAfter, idAfter = blob.Created, blob.ID
		}
		if len(candidates) < 100 {
			return nil
		}
	}
}
