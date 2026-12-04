// 插件的自检：node test/run.mjs
//
// 不联网的部分用替换掉的 fetch 固定接口回答；最后一项是真实搜索，网络不通
// 时会失败，可以加 --offline 跳过。

import assert from 'node:assert/strict';

const offline = process.argv.includes('--offline');
const settings = {};
globalThis.host = { setting: (key) => settings[key] || '' };

const index = await import('../index.js');
let passed = 0;

async function check(name, run) {
  try {
    await run();
    passed += 1;
    console.log(`ok   ${name}`);
  } catch (error) {
    console.error(`FAIL ${name}: ${error && error.stack ? error.stack : error}`);
    process.exitCode = 1;
  }
}

// withAnswer replaces fetch for one call and answers with the given JSON, then
// reports the URL the plugin asked for.
async function withAnswer(answer, run) {
  const realFetch = globalThis.fetch;
  const asked = [];
  globalThis.fetch = (url) => {
    asked.push(String(url));
    return Promise.resolve(new Response(JSON.stringify(answer), {
      status: 200,
      headers: { 'content-type': 'application/json' },
    }));
  };
  try {
    const value = await run();
    return { value, asked };
  } finally {
    globalThis.fetch = realFetch;
  }
}

const rows = [
  {
    id: '1846489646', name: '嘉宾', artist: ['A', 'B'], album: '嘉宾',
    pic_id: '109951165994863998', url_id: '1846489646', lyric_id: '1846489646',
    source: 'netease',
  },
  {
    id: 'BV11i421r752', name: '翻唱', artist: ['C'], album: '电台',
    pic_id: '//i0.hdslb.com/bfs/archive/x.jpg', url_id: 'BV11i421r752', lyric_id: 'BV11i421r752',
    source: 'bilibili',
  },
];

await check('search asks the interface and keeps both ids in the track', async () => {
  const { value, asked } = await withAnswer(rows, () => index.search({ query: '嘉宾', kind: 'tracks', offset: 0 }));
  assert.match(asked[0], /types=search/);
  assert.match(asked[0], /source=netease/);
  assert.match(asked[0], /count=30/);
  assert.match(asked[0], /pages=1/);
  assert.equal(value.tracks.length, 2);
  assert.equal(value.tracks[0].id, 'gd:netease:1846489646:1846489646');
  assert.deepEqual(value.tracks[0].artists, [{ name: 'A' }, { name: 'B' }]);
  assert.equal(value.tracks[0].album.name, '嘉宾');
  assert.equal(value.tracks[0].duration, 0);
  assert.equal(value.tracks[0].album.imageUrl, '');
});

await check('a direct picture address becomes the cover', async () => {
  const { value } = await withAnswer(rows, () => index.search({ query: '嘉宾', kind: 'tracks', offset: 0 }));
  assert.equal(value.tracks[1].album.imageUrl, 'https://i0.hdslb.com/bfs/archive/x.jpg');
});

await check('the next page follows the offset', async () => {
  const { asked } = await withAnswer(rows, () => index.search({ query: '嘉宾', kind: 'tracks', offset: 30 }));
  assert.match(asked[0], /pages=2/);
});

await check('stream asks for the configured bitrate', async () => {
  settings.quality = 'flac24bit';
  try {
    const { value, asked } = await withAnswer(
      { url: 'https://m701.music.126.net/a.flac', br: 999, size: 1 },
      () => index.stream({ id: 'gd:netease:1846489646:1846489646' }),
    );
    assert.match(asked[0], /types=url/);
    assert.match(asked[0], /id=1846489646/);
    assert.match(asked[0], /br=999/);
    assert.equal(value.url, 'https://m701.music.126.net/a.flac');
    assert.equal(value.type, 'flac');
    assert.equal(value.quality, 'flac24bit');
  } finally {
    settings.quality = '';
  }
});

await check('stream upgrades a cleartext CDN address', async () => {
  const { value } = await withAnswer(
    { url: 'http://m801.music.126.net/a.mp3', br: 320 },
    () => index.stream({ id: 'gd:netease:1846489646:1846489646' }),
  );
  assert.equal(value.url, 'https://m801.music.126.net/a.mp3');
  assert.equal(value.quality, '320k');
  assert.equal(value.type, 'mp3');
});

await check('an empty address is an error', async () => {
  await withAnswer({ url: '', br: -1 }, async () => {
    await assert.rejects(
      () => index.stream({ id: 'gd:netease:1846489646:1846489646' }),
      /没有给出播放地址/,
    );
  });
});

await check('lyrics return the translation when there is one', async () => {
  const { value, asked } = await withAnswer(
    { lyric: '[00:00.00]hi', tlyric: '[00:00.00]你好' },
    () => index.lyrics({ id: 'gd:netease:1846489646:1846489646' }),
  );
  assert.match(asked[0], /types=lyric/);
  assert.match(asked[0], /id=1846489646/);
  assert.equal(value.lrc, '[00:00.00]hi');
  assert.equal(value.translation, '[00:00.00]你好');
});

await check('an unknown platform falls back to netease', async () => {
  settings.source = 'kuwo';
  try {
    const { asked } = await withAnswer(rows, () => index.search({ query: '嘉宾' }));
    assert.match(asked[0], /source=netease/);
  } finally {
    settings.source = '';
  }
});

await check('a bad track id is refused', async () => {
  await assert.rejects(() => index.stream({ id: 'not-a-track' }), /编号无效/);
});

if (!offline) {
  await check('the live interface answers a search', async () => {
    settings.source = 'netease';
    const answer = await index.search({ query: '嘉宾', kind: 'tracks', offset: 0 });
    assert.ok(answer.tracks.length > 0, '没有搜索结果');
    assert.match(answer.tracks[0].id, /^gd:netease:/);
    assert.ok(answer.tracks[0].name.length > 0);
  });
}

console.log(`\n${passed} passed`);
