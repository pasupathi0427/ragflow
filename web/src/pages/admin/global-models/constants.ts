/**
 * Model types a global model can have. `storedKey` is the type name the page
 * uses for labels, checkboxes and defaults; `requestKey` is what the page
 * sends, because the admin request client snake-cases top-level keys and
 * "speech2text" would become "speech_2_text". The server accepts both names.
 */
export const GlobalModelTypes = [
  { storedKey: 'chat', requestKey: 'chat' },
  { storedKey: 'embedding', requestKey: 'embedding' },
  { storedKey: 'rerank', requestKey: 'rerank' },
  { storedKey: 'speech2text', requestKey: 'asr' },
  { storedKey: 'vlm', requestKey: 'vlm' },
  { storedKey: 'tts', requestKey: 'tts' },
  { storedKey: 'ocr', requestKey: 'ocr' },
  { storedKey: 'decision', requestKey: 'decision' },
] as const;

export type GlobalModelTypeKey = (typeof GlobalModelTypes)[number]['storedKey'];

const RequestKeyByStoredKey: Record<GlobalModelTypeKey, string> =
  Object.fromEntries(
    GlobalModelTypes.map(({ storedKey, requestKey }) => [
      storedKey,
      requestKey,
    ]),
  ) as Record<GlobalModelTypeKey, string>;

/**
 * The name the server's model verification understands for a type: it checks
 * "asr" and "vlm", not "speech2text". Saving accepts both names.
 */
export const toRequestModelType = (type: GlobalModelTypeKey): string =>
  RequestKeyByStoredKey[type] ?? type;

// Other spellings the server returns for a type, e.g. "asr" in a model's
// model_types or "image2text" from older data.
const StoredKeyByAlias: Record<string, GlobalModelTypeKey> = {
  asr: 'speech2text',
  vision: 'vlm',
  image2text: 'vlm',
};

/** Maps a type name from the server to the page's name for that type. */
export const toStoredModelType = (type: string): string =>
  StoredKeyByAlias[type] ?? type;

export const DefaultMaxTokens = 8192;
