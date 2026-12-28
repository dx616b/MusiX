export interface Quality {
  format?: string
  detail?: string
  year?: string
}

const FORMATS: [RegExp, string][] = [
  [/\bflac\b/i, 'FLAC'],
  [/\balac\b/i, 'ALAC'],
  [/\bdsd(64|128|256)?\b/i, 'DSD'],
  [/\b(wav|aiff?)\b/i, 'WAV'],
  [/\bape\b/i, 'APE'],
  [/\bmp3\b/i, 'MP3'],
  [/\b(aac|m4a)\b/i, 'AAC'],
  [/\b(ogg|opus)\b/i, 'OGG'],
  [/\bwma\b/i, 'WMA'],
]

const DETAILS: [RegExp, (m: RegExpMatchArray) => string][] = [
  [/\b(24)[ -]?bit\b/i, () => '24-bit'],
  [/\bv0\b/i, () => 'V0'],
  [/\bv2\b/i, () => 'V2'],
  [/\b(320|256|192|128)\s?(k|kbps|kb\/s)?\b/i, (m) => `${m[1]} kbps`],
]

export function parseQuality(title: string): Quality {
  const q: Quality = {}
  for (const [re, name] of FORMATS) {
    if (re.test(title)) {
      q.format = name
      break
    }
  }
  for (const [re, fmt] of DETAILS) {
    const m = title.match(re)
    if (m) {
      q.detail = fmt(m)
      break
    }
  }
  const y = title.match(/\b(19[5-9]\d|20[0-4]\d)\b/)
  if (y) q.year = y[1]
  return q
}
