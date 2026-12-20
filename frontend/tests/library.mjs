import assert from 'node:assert/strict'
import { arrange, category, readOrder } from '../src/lib/library.ts'

const first = {filename:'File 10.mp4',size:100,downloaded:90,createdAt:10,status:'paused',position:1}
const second = {filename:'File 2.mp4',size:200,downloaded:10,createdAt:20,status:'failed',position:2}
for (const [key,expected] of Object.entries({name:2,size:1,added:1,progress:2,status:2,queue:1,completed:1})) {
  for (const descending of [true,false]) {
    const items = [{...first,completedAt:10},{...second,completedAt:20}]
    assert.equal(arrange(items,{key,descending,grouped:false},0)[0].items[0].position, descending ? 3-expected : expected)
  }
}
for (const descending of [true,false]) {
  const items = [first,{...second, completedAt:20}]
  assert.equal(arrange(items,{key:'completed',descending,grouped:false},0)[0].items[1],first)
}
assert.equal(arrange([{...first,createdAt:0}],readOrder('added:desc:day'),Date.now())[0].title,'Date unavailable')
assert.equal(readOrder('constructor:asc:flat').key,'queue')
for (const [filename,contentType,expected] of [
  ['song.FLAC',undefined,'Audio'],['movie.bin','video/mp4; charset=utf-8','Videos'],
  ['book.pdf','application/octet-stream','Documents'],['file.7z',undefined,'Archives'],
  ['installer.apk','application/zip','Apps'],['image.jpg','image/jpeg','Other'],
]) assert.equal(category({filename,contentType}),expected)
console.log('Passed file categories, both sort directions, missing dates and preference validation')
