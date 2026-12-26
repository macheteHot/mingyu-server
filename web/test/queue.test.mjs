import test from 'node:test'
import assert from 'node:assert/strict'
import { makeQueue, appendSongs, moveSong, removeSong, toggleShuffle } from '../src/queue.ts'

const songs = ['a', 'b', 'a', 'c'].map((id) => ({ id }))
const order = (q) => q.order.map((i) => q.songs[i].id)
const playing = (q) => q.songs[q.order[q.index]]

test('shuffle visits each occurrence once and preserves the playing occurrence', () => {
  const q = makeQueue(songs, false, 2)
  const mix = toggleShuffle(q)
  assert.equal(playing(mix), songs[2])
  assert.deepEqual([...mix.order].sort(), [0, 1, 2, 3])
  assert.deepEqual(toggleShuffle(mix), q)
})

test('play next, move and remove keep the cursor on the right duplicate', () => {
  let q = appendSongs(makeQueue(songs, false, 2), [{ id: 'x' }], true)
  assert.deepEqual(order(q), ['a', 'b', 'a', 'x', 'c'])
  q = moveSong(q, 0, 4)
  assert.equal(playing(q), songs[2])
  q = removeSong(q, 0)
  assert.equal(playing(q), songs[2])
  q = removeSong(q, q.index)
  assert.equal(playing(q).id, 'x')
  assert.deepEqual(order(q), ['x', 'c', 'a'])
})

test('removing the last entry and appending to empty are valid', () => {
  const empty = removeSong(makeQueue([songs[0]]), 0)
  assert.equal(empty.index, 0)
  assert.equal(playing(appendSongs(empty, songs, true)), songs[0])
})
