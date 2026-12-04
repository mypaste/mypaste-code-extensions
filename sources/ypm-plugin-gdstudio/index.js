// GD 音乐台音源 · YesPlayMusic 音乐来源插件
//
// 搜索、播放地址与歌词都来自 GD Studio 的聚合接口（music-api.gdstudio.xyz），
// 一个接口按 types 回答四种请求；平台由插件设置里的「平台」决定。接口当前
// 开放网易云、JOOX 与哔哩哔哩，QQ 音乐等平台由接口方随时开关。
//
// 接口限流是五分钟五十次请求，所以搜索结果不带封面：每首歌一张图会把一次
// 搜索变成三十次请求。
//
// 插件协议见 https://github.com/qier222/YesPlayMusic/blob/main/docs/plugins.zh-CN.md

const API = 'https://music-api.gdstudio.xyz/api.php';
const HEALTH = 'https://music-api.gdstudio.xyz/health';
const PAGE_SIZE = 30;
const PLATFORMS = ['netease', 'tencent', 'joox', 'bilibili'];
// 接口的 br 词表：740 是 16 位无损，999 是 24 位无损。
const QUALITY_BITS = { '128k': 128, '320k': 320, flac: 740, flac24bit: 999 };
const UA = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36';

export async function search({ query, kind, offset }) {
  if (kind && kind !== 'tracks') return { tracks: [], more: false };
  const keyword = String(query || '').trim();
  if (!keyword) return { tracks: [], more: false };
  const page = Math.max(1, Math.floor((Number(offset) || 0) / PAGE_SIZE) + 1);
  const rows = await getJSON(api('search', { name: keyword, count: PAGE_SIZE, pages: page }));
  const list = Array.isArray(rows) ? rows : [];
  return { tracks: list.map(toTrack), more: list.length >= PAGE_SIZE };
}

export async function stream({ id }) {
  const song = parseID(id);
  const bits = bitsFor(setting('quality'));
  const answer = await getJSON(api('url', { source: song.source, id: song.urlID, br: bits }));
  const url = secure(String((answer && answer.url) || ''));
  if (!url) throw new Error('GD 音乐台没有给出播放地址（可能已下架，或接口暂时关闭了这个平台）');
  return { url, type: typeOf(url, bits), quality: wordFor(bits) };
}

export async function lyrics({ id }) {
  const song = parseID(id);
  const answer = await getJSON(api('lyric', { source: song.source, id: song.lyricID }));
  return {
    lrc: String((answer && answer.lyric) || ''),
    translation: String((answer && answer.tlyric) || ''),
  };
}

export async function testConnection({ settings }) {
  const platform = platformFrom(settings && settings.source);
  const answer = await getJSON(HEALTH);
  if (!answer || answer.status !== 'ok') return 'GD 音乐台没有回应';
  return `接口可用，当前平台是 ${platform}`;
}

function setting(key) {
  try {
    const value = host.setting(key);
    return typeof value === 'string' ? value.trim() : '';
  } catch (error) {
    return '';
  }
}

function platformFrom(value) {
  const asked = String(value || setting('source') || '');
  return PLATFORMS.indexOf(asked) >= 0 ? asked : 'netease';
}

function api(types, params) {
  const parts = [`types=${encodeURIComponent(types)}`, `source=${encodeURIComponent(platformFrom(params.source))}`];
  for (const key of Object.keys(params)) {
    if (key === 'source') continue;
    parts.push(`${encodeURIComponent(key)}=${encodeURIComponent(String(params[key]))}`);
  }
  return `${API}?${parts.join('&')}`;
}

async function getJSON(url) {
  const response = await fetch(url, { headers: { 'User-Agent': UA } });
  if (!response.ok) throw new Error(`接口返回 ${response.status}`);
  const text = await response.text();
  try {
    return JSON.parse(text);
  } catch (error) {
    throw new Error('接口没有返回 JSON');
  }
}

// one track id carries everything the later calls need: the platform and the
// two ids the interface uses for the address and for the lyric.
function trackID(source, urlID, lyricID) {
  return `gd:${source}:${encodeURIComponent(urlID)}:${encodeURIComponent(lyricID)}`;
}

function parseID(value) {
  const parts = String(value == null ? '' : value).split(':');
  if (parts.length < 4 || parts[0] !== 'gd' || !parts[2]) throw new Error('这首歌的编号无效');
  return {
    source: PLATFORMS.indexOf(parts[1]) >= 0 ? parts[1] : 'netease',
    urlID: decodeURIComponent(parts[2]),
    lyricID: decodeURIComponent(parts[3] || parts[2]),
  };
}

function toTrack(row) {
  const source = PLATFORMS.indexOf(String(row.source || '')) >= 0 ? row.source : platformFrom('');
  const urlID = String(row.url_id || row.id || '');
  const lyricID = String(row.lyric_id || row.id || '');
  const picID = String(row.pic_id || '');
  const artists = Array.isArray(row.artist) ? row.artist : [];
  return {
    id: trackID(source, urlID, lyricID),
    name: String(row.name || ''),
    artists: artists.map((name) => ({ name: String(name || '') })),
    album: {
      id: picID,
      name: String(row.album || ''),
      // 哔哩哔哩的 pic_id 是一张完整图片地址，可以直接当封面用；其他平台
      // 的 pic_id 还要再请求一次接口才换得到地址。
      imageUrl: /^(https?:)?\/\//.test(picID) ? secure(picID) : '',
    },
    duration: 0,
  };
}

function bitsFor(quality) {
  const configured = String(quality || '').trim() || setting('quality') || '320k';
  if (QUALITY_BITS[configured]) return QUALITY_BITS[configured];
  if (configured === 'lossless') return QUALITY_BITS.flac;
  if (configured === 'high') return QUALITY_BITS['320k'];
  if (configured === 'standard') return QUALITY_BITS['128k'];
  return QUALITY_BITS['320k'];
}

function wordFor(bits) {
  if (bits >= 999) return 'flac24bit';
  if (bits >= 740) return 'flac';
  if (bits >= 320) return '320k';
  return '128k';
}

// secure upgrades a plain-http address on a music CDN to https. The player runs
// in a web view that refuses cleartext media from some builds, and every CDN
// here serves TLS; any other host is left exactly as the interface gave it.
function secure(url) {
  const text = String(url || '');
  if (text.startsWith('//')) return `https:${text}`;
  const match = /^http:\/\/([^/?#]+)/.exec(text);
  if (!match) return text;
  const host = match[1].replace(/:\d+$/, '').toLowerCase();
  const trusted = /(^|\.)(qq\.com|gtimg\.cn|music\.126\.net|kugou\.com|kuwo\.cn|migu\.cn|hdslb\.com|joox\.com)$/.test(host);
  return trusted ? `https://${text.slice(7)}` : text;
}

function typeOf(url, bits) {
  if (bits >= 740) return 'flac';
  const path = String(url).split('?')[0].toLowerCase();
  if (path.endsWith('.flac')) return 'flac';
  if (path.endsWith('.m4a') || path.endsWith('.aac')) return 'aac';
  return 'mp3';
}
