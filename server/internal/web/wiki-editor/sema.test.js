import {test} from 'node:test'
import {deflateRawSync} from 'node:zlib'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {compileSema} from './sema_source.js'
import {readSema,preserveSema,semaRemoval} from './sema_model.js'
import {semaSample,semaStorage} from './sema.js'
import {language,blocks,insertion,removeDiagramBlock} from './diagrams.js'
import {prepare} from './modules.js'
import {expand,parseXML} from './sema_legacy.js'

test('Новые блоки используют sema, старые имена лишь читаются',()=>{
 assert.equal(language('draw.io'),'sema')
 assert.equal(language('DRAWIO'),'sema')
 const body=insertion('',0,'sema').changes.insert
 assert.match(body,/^```sema\n/)
 assert.equal(readSema(blocks(body)[0].code).blocks.length,2)
 const legacy='До\n~~~draw.io\n<mxGraphModel/>\n~~~\nПосле'
 assert.equal(blocks(legacy)[0].kind,'sema')
 assert.equal(semaStorage(blocks(legacy)[0].code).legacy,true)
})
test('Нативная схема и редактирование сохраняют данные и идентификаторы',()=>{
 const original=readSema(semaSample)
 const result=structuredClone(original)
 result.blocks[0].text='Новая подпись'
 const saved=JSON.stringify(result)
 assert.deepEqual(readSema(saved),result)
 preserveSema(original,result)
 assert.throws(()=>preserveSema(original,{...result,links:[]}),/идентификатор/)
 assert.throws(()=>readSema(JSON.stringify({...result,links:[{id:'x',from:'a',to:'missing'}]})),/стрелки/)
 const body='До\n~~~sema\n'+semaSample+'\n~~~\nПосле'
 const item=blocks(body)[0],change=prepare(body,'sema',0,item).change(saved)
 assert.equal(body.slice(0,change.from)+change.insert+body.slice(change.to),'До\n~~~sema\n'+saved+'\n~~~\nПосле')
})
test('Короткий текст сохраняется в совместимой оболочке',async()=>{
 const source='flowchart LR\nA(Начало) -> B{Готово?}\nB -> A : Ещё раз'
 const raw=JSON.stringify({version:1,id:'plan',source})
 assert.deepEqual(semaStorage(raw),{id:'plan',source})
 assert.throws(()=>semaStorage(JSON.stringify({version:1,id:'plan',source,blocks:[]})))
 const before=readSema(JSON.stringify(await compileSema(source,'plan')))
 const after=readSema(JSON.stringify(await compileSema(source.replace('Начало','Обновлено'),'plan')))
 assert.equal(before.blocks[0].id,after.blocks[0].id)
 assert.deepEqual(before.links.map(v=>v.id),after.links.map(v=>v.id))
})
test('Целиком читает последовательность Сёмы, вложенность и ответы',
 {skip:!process.env.SEMA_TEST_SEQUENCE},async()=>{
 const source=readFileSync(process.env.SEMA_TEST_SEQUENCE,'utf8')
 const model=readSema(JSON.stringify(await compileSema(source,'sequence-test')))
 assert.equal(model.links.length,26)
 assert.equal(model.blocks.filter(v=>v.shape==='lifeline').length,5)
 assert.equal(model.blocks.filter(v=>v.shape==='frame').length,8)
 assert.equal(model.links.find(v=>v.from===v.to).points.length,4)
 assert.ok(model.links.some(v=>v.dashed))
 assert.ok(model.blocks.some(v=>v.id.endsWith('-note')))
 await assert.rejects(compileSema('sequenceDiagram\nalt Только если\nA->>B: Запрос','invalid'),/Строка 2/)
})

test('Сжатый XML читается локально, декларации сущностей отвергаются до разбора',async()=>{
 const source='<mxGraphModel><root label="Пример + %"/></mxGraphModel>'
 const packed=deflateRawSync(encodeURIComponent(source)).toString('base64')
 assert.equal(await expand(packed),source)
 assert.throws(()=>parseXML('<!DOCTYPE mxGraphModel [<!ENTITY x SYSTEM "file:///ignored">]><mxGraphModel/>'))
})
test('Удаление объекта явно убирает его стрелки, исходник остаётся доступен для отмены',()=>{
 const original=readSema(semaSample)
 const arrow=semaRemoval(original,'a-b')
 assert.equal(arrow.blocks.length,2)
 assert.equal(arrow.links.length,0)
 const next=semaRemoval(original,'a')
 assert.deepEqual(next.blocks.map(v=>v.id),['b'])
 assert.equal(next.links.length,0)
 assert.equal(original.blocks.length,2)
 assert.equal(original.links.length,1)
 assert.throws(()=>preserveSema(original,next))
 assert.throws(()=>semaRemoval({...original,blocks:[...original.blocks,{id:'child',parent:'a'}]},'a'),/вложенные/)
})
test('Удаление из каталога затрагивает только выбранный закрытый блок Markdown',()=>{
 const fence='~~~sema\n'+semaSample+'\n~~~\n',body='Начало\n'+fence+'Середина\n'+fence+'Конец'
 const item=blocks(body)[1]
 const change=removeDiagramBlock(body,item)
 assert.equal(body.slice(0,change.from)+body.slice(change.to),'Начало\n'+fence+'Середина\nКонец')
 assert.equal(removeDiagramBlock(body.replace(semaSample,'{}').replace(semaSample,'{}'),item),null)
 const open='~~~sema\n'+semaSample+'\n'
 assert.equal(removeDiagramBlock(open,blocks(open)[0]),null)
})
test('Короткие схемы поддерживают вложенные фрагменты и шкалу времени',async()=>{
 const diagram=await compileSema('sequenceDiagram\nautonumber\nalt Есть ответ\nA->>B: Запрос\nB-->>B: Проверить\nelse Нет ответа\nA-->>B: Повтор\nend','test')
 assert.equal(diagram.blocks.filter(v=>v.shape==='lifeline').length,2)
 assert.equal(diagram.links.find(v=>v.from===v.to).points.length,4)
 const timing=readSema(JSON.stringify(await compileSema('timingDiagram\n0: Ожидание\n20: Работа\n300: Готово','timing')))
 assert.equal(timing.links.find(v=>v.id==='timing-step').points.length,6)
})
