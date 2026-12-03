import { strict as assert } from 'node:assert'
import { test } from 'node:test'
import { formatKeyCode, parseRoomInput } from '../src/roomInput.ts'
import { translator } from '../src/i18n.ts'

test('parseRoomInput accepts valid room IDs and Bilibili live URLs including share text', () => {
  assert.equal(parseRoomInput('  22637261  '), '22637261')
  assert.equal(parseRoomInput('18446744073709551615'), '18446744073709551615')
  assert.equal(parseRoomInput('https://live.bilibili.com/22637261'), '22637261')
  assert.equal(parseRoomInput('http://live.bilibili.com/22637261/?foo=bar'), '22637261')
  assert.equal(parseRoomInput('live.bilibili.com/22637261'), '22637261')
  assert.equal(parseRoomInput('https://live.bilibili.com/blanc/22637261?broadcast_type=0'), '22637261')
  assert.equal(parseRoomInput('live.bilibili.com/h5/22637261#top'), '22637261')
  assert.equal(parseRoomInput('【主播的直播间】https://live.bilibili.com/blanc/22637261?spm=1'), '22637261')
  assert.equal(parseRoomInput('【主播的直播间】live.bilibili.com/22637261，快来看'), '22637261')
})

test('parseRoomInput rejects spoofed paths, foreign hosts, userinfo, and uint64 overflow', () => {
  assert.equal(parseRoomInput(''), '')
  assert.equal(parseRoomInput('0'), '')
  assert.equal(parseRoomInput('18446744073709551616'), '')
  assert.equal(parseRoomInput('https://example.invalid/live.bilibili.com/42'), '')
  assert.equal(parseRoomInput('example.invalid/live.bilibili.com/42'), '')
  assert.equal(parseRoomInput('https://evil-live.bilibili.com/42'), '')
  assert.equal(parseRoomInput('https://live.bilibili.com@evil.invalid/42'), '')
  assert.equal(parseRoomInput('https://user@live.bilibili.com/42'), '')
  assert.equal(parseRoomInput('https://live.bilibili.com:8443/42'), '')
  assert.equal(parseRoomInput('https://live.bilibili.com/other/42'), '')
  assert.equal(parseRoomInput('https://live.bilibili.com/42/extra'), '')
  assert.equal(parseRoomInput('https://live.bilibili.com/18446744073709551616'), '')
  assert.equal(parseRoomInput('https://space.bilibili.com/12345'), '')
})

test('formatKeyCode converts DOM key codes into readable localized labels', () => {
  const t = translator('zh-Hans')
  assert.equal(formatKeyCode('', t), '—')
  assert.equal(formatKeyCode('Space', t), '空格')
  assert.equal(formatKeyCode('KeyM', t), 'M')
  assert.equal(formatKeyCode('Digit1', t), '1')
  assert.equal(formatKeyCode('ArrowLeft', t), '左方向键')
  assert.equal(formatKeyCode('Slash', t), '/')
})
