// Set avatarDatasetId to BIN_TO_UUID(dataset_id) from the paired MySQL database.
const expectedDataset = UUID(avatarDatasetId);
const owners = db.getCollection('avatar_storage_owner');
const ownerKey = { _id: 'mysql' };
const assertOwner = (owner) => {
  if (owner && EJSON.stringify(owner.dataset_id ?? null) !== EJSON.stringify(expectedDataset)) {
    throw new Error('Avatar database already belongs to a different MySQL dataset');
  }
};
assertOwner(owners.findOne(ownerKey));

const [avatars] = db.getCollectionInfos({ name: 'avatar_blob' });
const validator = avatars?.options?.validator;
if (!validator?.$and?.[0]?.$jsonSchema?.properties) {
  throw new Error('Run 001_avatar.js against the paired database first');
}
// Existing blobs remain readable. Only blobs stamped at write time can be reaped.
validator.$and[0].$jsonSchema.properties.dataset_id = { bsonType: 'binData' };
const updated = db.runCommand({ collMod: 'avatar_blob', validator, validationLevel: 'strict', validationAction: 'error' });
if (updated.ok !== 1) {
  throw new Error('Could not update the avatar_blob validator');
}
db.getCollection('avatar_blob').createIndex({ dataset_id: 1, created_at: 1, _id: 1 });
owners.updateOne(ownerKey, { $setOnInsert: { dataset_id: expectedDataset } }, { upsert: true });
assertOwner(owners.findOne(ownerKey));
