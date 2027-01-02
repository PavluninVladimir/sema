import test from 'node:test'
import assert from 'node:assert/strict'
import {projectKeys,previewActions} from './property-batch.js'

test('Свойства общей базы отделены от проектов и служебных полей',()=>{
  const pages=[{Project:'',PropertyTypes:{Цена:'number',tags:'tags',Шаблон:'checkbox'}},
    {Project:'P',PropertyTypes:{Цена:'text',aliases:'list',Тип:'text'}},
    {Project:'P',PropertyTypes:{Цена:'number'}}]
  assert.deepEqual(projectKeys(pages,''),[['Цена',new Set(['number'])]])
  assert.deepEqual(projectKeys(pages,'P'),[['Цена',new Set(['text','number'])]])
  assert.deepEqual(projectKeys(pages,'X'),[])
})
test('Применение доступно только по итогам успешного предпросмотра',()=>{
  const valid={Token:'v',Changed:2,Blocked:0}
  assert.deepEqual(previewActions(valid),{apply:true,undo:false})
  for(const change of [{Token:''},{Blocked:1},{Changed:0}])assert.equal(previewActions({...valid,...change}).apply,false)
  assert.deepEqual(previewActions({Undo:'operation'}),{apply:false,undo:true})
})

import {front} from './properties.js'
test('Новый тип заполненных дат определяется значением после преобразования',()=>{
  const values=front('---\nДата: "30.12.2026"\nДата встречи: "2026-12-30 12:00"\nДата проверки: ""\n---\n')
  assert.deepEqual(values.fields.map(f=>f.kind),['text','text','date'])
})
