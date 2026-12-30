import test from 'node:test'
import assert from 'node:assert/strict'
import {taskPositions,wordCount} from './markers.js'

test('Позиции флажков исключают пример кода и учитывают вложенные пункты',()=>{
  const text='---\ntags: [план]\n---\n~~~\n- [ ] пример\n~~~\n- План\n  - [x] шаг\n- [ ] итог'
  assert.deepEqual(taskPositions(text),[text.indexOf('x]'),text.lastIndexOf(' ]')])
})
test('Свойства не входят в число слов',()=>{
  const meta='---\ntags: [план]\n---\n'
  assert.equal(wordCount(meta),0)
  assert.equal(wordCount(meta+'Два слова'),2)
})
