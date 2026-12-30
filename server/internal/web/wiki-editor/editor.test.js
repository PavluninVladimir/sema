import test from 'node:test'
import assert from 'node:assert/strict'
import {EditorState} from '@codemirror/state'
import {markdown,markdownLanguage} from '@codemirror/lang-markdown'
import {mode,live,setMode} from './live.js'
import {front,editField,template} from './properties.js'
const doc='---\ncreated: 2026-12-29\nreview: 2027-01-11T09:30:00\ntags:\n  - проект\n  - встречи/план\naliases:\n  - Итоги встречи\nготово: false\nоценка: 0\nпроект: "[[Встреча]]"\n---\n## Повестка\n\nДо **пятницы** сверить [[Встреча]] и `релиз`.\n- [ ] Сверить сроки\n'
test('Свойства и тело независимы',()=>{
 const f=front(doc)
 assert.equal(f.fields.length,7)
 assert.equal(f.fields[5].value,0)
 assert.equal(editField(doc,f.fields[4],true),doc.replace('false','true'))
 const next=template(doc,'Инструкция')
 assert.equal(template(next,'Инструкция'),next)
 assert.ok(next.endsWith(doc.slice(f.end)))
 assert.equal(front(next).fields.find(f=>f.key==='Проверено').value,false)
 assert.equal(front('---\nx: 1\nx: 2\n---\nТекст').error,true)
})
test('Маркировка только под курсором, задача и режим исходника',()=>{
 const state=EditorState.create({doc,selection:{anchor:doc.indexOf('пятницы')+2},extensions:[markdown({base:markdownLanguage}),mode,live]})
 const hidden=[]
 state.field(live).between(0,doc.length,(a,b,v)=>{if(!v.spec.class)hidden.push(doc.slice(a,b))})
 assert.ok(hidden.includes('[['),hidden.join(','))
 assert.ok(!hidden.includes('**'))
 assert.ok(hidden.includes('[ ]'),hidden.join(','))
 assert.equal(state.doc.lineAt(front(doc).end).number,13)
 const next=state.update({effects:setMode.of('source')}).state
 assert.equal(next.field(live).size,0)
 assert.equal(next.doc.toString(),doc)
})
test('Комментарии, неизвестные поля и переносы не теряются',()=>{
 const text='---\n# памятка\nсложное:\n  ключ: значение\nготово: false # флажок\n---\nТекст\n'
 assert.equal(editField(text,front(text).fields[1],true),text.replace('false','true'))
 assert.equal(front('---\n[1,2]\n---\n').error,true)
 assert.equal(front('Текст\n---\nпояснение\n---\n').end,0)
})

import {remember,recover} from './drafts.js'
test('Восстановление формы до первой записи и повторное подключение',()=>{
 const storage={getItem(k){return this[k]},setItem(k,v){this[k]=v},removeItem(k){delete this[k]}}
 const page={ID:'A'.repeat(26),Title:'Тест',Body:'Фрагмент',Version:0}
 const fresh={...page,ID:'B'.repeat(26),Title:'',Body:''}
 remember(storage,'new:task:1',page,true)
 assert.equal(recover(storage,'new:task:1',fresh,[]).ID,page.ID)
 assert.equal(recover(storage,'new:task:2',fresh,[]),undefined)
 assert.equal(recover(storage,'new:task:1',fresh,[page]),undefined)
 assert.equal(recover(storage,'edit',{...page,Version:2,Body:'Сервер'},[]).Body,'Фрагмент')
 remember(storage,'edit',page,false)
 assert.equal(recover(storage,'new:task:1',fresh,[]),undefined)
})
import {moveField} from './properties.js'
test('Порядок свойств, список и пустой заголовок',()=>{
  const text='---\n# памятка\ntags:\n  - экскурсии\n  - планы\nдата: 2026-02-21\nготово: true # проверено\n---\nТекст\n'
  const moved=moveField(text,0,2)
  assert.equal(front(moved).fields[2].key,'tags')
  assert.equal(moveField(moved,2,0),text)
  assert.equal(front('---\n---\nТекст').fields.length,0)
})

import {documentTags,meetingFields} from './properties.js'
test('Теги текста и свойств',()=>{
 const s='---\ntags: [Встреча, проект/а]\n---\n# Заголовок #встреча #Проект/А (#дела)\n`#код` [[Заметка#раздел]] https://x/#url\n~~~\n#код\n~~~\n#итог'
 assert.deepEqual([...documentTags(s).values()],['Встреча','проект/а','дела','итог'])
})
test('Шаблон встречи дополняет только отсутствующие свойства',()=>{
 for(const s of ['#встреча','---\ntags: [Встреча]\nпроект: Сёма\n---\nТекст']){
   const next=meetingFields(s)
   assert.equal(meetingFields(next),next)
   assert.deepEqual(front(next).fields.filter(f=>f.key!=='tags').map(f=>f.key.toLowerCase()).sort(),['дата','проект','решения','участники'])
   if(s.includes('Сёма'))assert.ok(next.includes('проект: Сёма'))
 }
 assert.equal(meetingFields('#встреча/план'),'#встреча/план')
})
