import test from 'node:test'
import assert from 'node:assert/strict'
import {formats,samples,blocks,insertion,structure} from './diagrams.js'
import {EditorState} from '@codemirror/state'
import {markdown,markdownLanguage} from '@codemirror/lang-markdown'
import {mode,decorate,setMode} from './live.js'

test('Четыре шаблона сохраняют свойства, выбор кода и окружающий Markdown',()=>{
 const original='---\ntags: [план]\n---\n# Карта\n'
 for(const [kind] of formats){
   const {changes,selection}=insertion(original,original.length,kind)
   const body=original+changes.insert+'Дальше'
   const [item]=blocks(body)
   assert.equal(item.kind,kind)
   assert.equal(item.from,selection.anchor)
   assert.equal(item.code,samples.get(kind))
   assert.equal(body.slice(selection.anchor,selection.head),item.code)
   assert.equal(insertion(original,1,kind),null)
 }
})
test('Предпросмотр создаёт блок только в чтении, не меняет текст',()=>{
 const doc=insertion('',0,'mermaid').changes.insert
 let state=EditorState.create({doc,extensions:[mode,markdown({base:markdownLanguage})]})
 const count=st=>{let n=0;decorate(st).between(0,doc.length,(_,__,d)=>{if(d.spec.widget?.block)n++});return n}
 assert.equal(count(state),0)
 state=state.update({effects:setMode.of('read')}).state
 assert.equal(count(state),1)
 assert.equal(state.doc.toString(),doc)
})
test('Переходы, подписи и неполные схемы',async()=>{
 const graph=await structure('mermaid','flowchart LR\nA[Проверка] -->|Да| B[Готово]\nA -->|Нет| A')
 assert.equal(graph.nodes.get('A'),'Проверка')
 assert.deepEqual(graph.edges,[['A','B','Да'],['A','A','Нет']])
 const sketch=await structure('excalidraw',samples.get('excalidraw'))
 assert.equal(sketch.nodes.get('a'),'Новый блок')
 await assert.rejects(structure('mermaid','sequenceDiagram\nA->>B: Кто?'))
 await assert.rejects(structure('excalidraw','{"elements":[{"type":"image","id":"a"}]}'))
 await assert.rejects(structure('bpmn','<!DOCTYPE x><x/>'))
})
import {replacement} from './diagrams.js'
import {layout} from './graph.js'
test('Граф сохраняет один узел на блок и размещает ветви и циклы',async()=>{
 const graph=await structure('mermaid','flowchart LR\nA-->B{Решение}\nB-->|Да|C\nB-->|Нет|D\nD-->A')
 const {points}=layout(graph)
 assert.equal(graph.shapes.get('B'),'gate')
 assert.equal(points.size,4)
 assert.ok(points.get('B')[0]>points.get('A')[0])
 assert.notDeepEqual(points.get('C'),points.get('D'))
})
test('Черновик не затирает изменения и не выходит из блока',()=>{
 const body=insertion('',0,'mermaid').changes.insert+'После'
 const [item]=blocks(body)
 assert.equal(replacement(' '+body,item,'test'),null)
 assert.equal(replacement(body,item,'test\n'+String.fromCharCode(96).repeat(3)+'\n# Вне блока'),null)
 assert.ok(replacement(body,item,'flowchart LR\nА-->Б'))
 const second=insertion(body,item.from+4,'bpmn').changes
 const next=body.slice(0,second.from)+second.insert+body.slice(second.from)
 assert.deepEqual(blocks(next).map(b=>b.kind),['mermaid','bpmn'])
})
