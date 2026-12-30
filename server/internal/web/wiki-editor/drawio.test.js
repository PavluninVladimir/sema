import test from 'node:test'
import assert from 'node:assert/strict'
import {geometry,boundary} from './drawio.js'
import {prepare} from './modules.js'
import {blocks} from './diagrams.js'
test('Стрелка заканчивается на границе фигуры',()=>{
 const target={cx:150,cy:150}
 assert.deepEqual(boundary(geometry(0,0,100,100),target),[100,100])
 assert.deepEqual(boundary(geometry(0,0,100,100,'rhombus;'),target),[75,75])
 const [x,y]=boundary(geometry(0,0,100,100,'shape=ellipse;'),target)
 assert.ok(Math.abs(Math.hypot(x-50,y-50)-50)<1e-8)
})
test('Связь при перемещении и совпадении центров остаётся конечной',()=>{
 const a=geometry(0,0,80,40)
 assert.deepEqual(boundary(a,a),[40,20])
 assert.deepEqual(boundary(a,geometry(-150,0,80,40)),[0,20])
})
test('Изменение только выбранного блока draw.io сохраняет соседний текст',()=>{
 const body='До\n~~~draw.io\n<mxGraphModel/>\n~~~\nПосле'
 const item=blocks(body)[0]
 const updated='<mxGraphModel><root/></mxGraphModel>'
 const patch=prepare(body,'drawio',0,item).change(updated)
 assert.equal(body.slice(0,patch.from)+patch.insert+body.slice(patch.to),body.replace(item.code,updated))
})
