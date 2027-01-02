import test from 'node:test'
import assert from 'node:assert/strict'
import {snippets} from './snippets.js'

test('Два блока с одинаковым кодом, CRLF и вложенные ограды',()=>{
 const raw='До\r\n~~~go title\r\nx\r\n~~~\r\nПосле\r\n~~~go\r\nx\r\n~~~'
 const list=snippets(raw)
 const next=list[1].replace('a\n~~~\nb')
 assert.equal(next,'До\r\n~~~go title\r\nx\r\n~~~\r\nПосле\r\n~~~~go\r\na\r\n~~~\r\nb\r\n~~~~')
 assert.equal(snippets(next)[1].code,'a\n~~~\nb')
})
test('Схемы и незавершённый блок остаются в своём редакторе',()=>{
 const [diagram,empty,unfinished]=snippets('~~~sema\n{}\n~~~\n\n~~~\n~~~\n\n~~~go\nx')
 assert.equal(diagram,null)
 assert.equal(empty.code,'')
 assert.equal(unfinished,null)
})
