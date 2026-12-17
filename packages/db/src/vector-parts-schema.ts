// 候选空间与既有 knowledge_embeddings 独立，只有完成整条校验后才能检索。
export const VECTOR_PARTS_SCHEMA = `
CREATE TABLE IF NOT EXISTS knowledge_vector_parts (
  space TEXT NOT NULL,
  item_id TEXT NOT NULL REFERENCES knowledge_items(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  ordinal INTEGER NOT NULL,
  asset TEXT NOT NULL,
  digest TEXT NOT NULL,
  dimensions INTEGER NOT NULL,
  vector BLOB NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (space, item_id, kind, ordinal)
);
CREATE INDEX IF NOT EXISTS idx_vector_parts_item ON knowledge_vector_parts(item_id);
`;
