// Run with mongosh against the configured application database.
const collection = 'avatar_blob';
const validator = {
  $and: [
    {
      $jsonSchema: {
        bsonType: 'object',
        additionalProperties: false,
        required: ['_id', 'account_id', 'media_type', 'image_bytes', 'width', 'height', 'created_at'],
        properties: {
          _id: { bsonType: 'binData' },
          account_id: { bsonType: 'binData' },
          media_type: { enum: ['image/jpeg', 'image/png'] },
          image_bytes: { bsonType: 'binData' },
          width: { bsonType: 'int', minimum: 1, maximum: 4096 },
          height: { bsonType: 'int', minimum: 1, maximum: 4096 },
          created_at: { bsonType: 'date' },
        },
      },
    },
    {
      $expr: {
        $and: [
          { $eq: [{ $binarySize: '$_id' }, 16] },
          { $eq: [{ $binarySize: '$account_id' }, 16] },
          { $gte: [{ $binarySize: '$image_bytes' }, 1] },
          { $lte: [{ $binarySize: '$image_bytes' }, 1048576] },
          { $lte: [{ $multiply: ['$width', '$height'] }, 16000000] },
        ],
      },
    },
  ],
};
const options = { validator, validationLevel: 'strict', validationAction: 'error' };
if (db.getCollectionInfos({ name: collection }).length === 0) {
  db.createCollection(collection, options);
} else {
  const result = db.runCommand({ collMod: collection, ...options });
  if (result.ok !== 1) {
    throw new Error('Could not update the avatar_blob validator');
  }
}
db.getCollection(collection).createIndex({ created_at: 1, _id: 1 });
