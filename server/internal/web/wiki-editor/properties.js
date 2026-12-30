import {parseDocument,isSeq,isScalar,isMap} from 'yaml'

export const templates = {
  'Заметка': {},
  'Встреча': {'Дата встречи':'','Участники':[],'Протокол':''},
  'Решение': {'Статус':'Проект','Дата принятия':'','Ответственный':'','Связанные решения':[]},
  'Инструкция': {'Владелец':'','Версия документа':'','Дата проверки':'','Проверено':false}
}
export const kinds = {text:'Текст',list:'Список',number:'Число',checkbox:'Флажок',date:'Дата','datetime-local':'Дата и время',tags:'Теги'}
export function front(text) {
  if(!text.startsWith('---'))return {end:0,fields:[]}
  const match=/^---\r?\n([\s\S]*?)^---\r?(?:\n|$)/m.exec(text)
  if (!match || match.index) return {end:0,fields:[]}
  const doc=parseDocument(match[1],{schema:'core',uniqueKeys:true})
  const fields=[]
  const start=text.indexOf('\n')+1
  if(doc.errors.length || (doc.contents && !isMap(doc.contents)||doc.contents?.flow)) return {end:0,fields,error:true}
  for(const entry of doc.contents?.items || []) {
    if(!isScalar(entry.key)||!entry.value?.range) return {end:0,fields:[],error:true}
    const key=String(entry.key.value), v=entry.value
    const list=isSeq(v) && v.items.every(isScalar)
    const value=list?v.items.map(x=>String(x.value)):isScalar(v)?v.value:null
    const kind=key==='tags'?'tags':list?'list':typeof value==='boolean'?'checkbox':typeof value==='number'?'number':
      /^\d{4}-\d\d-\d\d$/.test(value)||(!value&&['Дата','Дата проверки','Дата принятия'].includes(key))?'date':
      /^\d{4}-\d\d-\d\dT\d\d:\d\d(:\d\d)?$/.test(value)||(!value&&key==='Дата встречи')?'datetime-local':'text'
    fields.push({key,value,kind,from:start+entry.key.range[0],keyEnd:start+entry.key.range[1],a:start+v.range[0],b:start+v.range[1],end:start+v.range[2]})
  }
  return {end:match[0].length,close:start+match[1].length,fields}
}
export function addFields(text, pairs) {
  const f=front(text)
  if(f.error) throw Error('Проверьте YAML в исходном тексте')
  const rows=pairs.filter(([key])=>!f.fields.some(x=>x.key===key)).map(([key,v])=>JSON.stringify(key)+': '+JSON.stringify(v)+'\n').join('')
  if(!rows) return text
  if(!f.end) return '---\n'+rows+'---\n'+text
  return text.slice(0,f.close)+rows+text.slice(f.close)
}
export function editField(text,field,value) {
  const raw=text.slice(field.a,field.b)
  return text.slice(0,field.a)+JSON.stringify(value)+(raw.endsWith('\n')?'\n':'')+text.slice(field.b)
}
export function template(text,type,fields=templates[type]){
  const old=front(text).fields.find(f=>f.key==='Тип')
  if(old) text=editField(text,old,type)
  return addFields(text,[['Тип',type],['tags',[]],['aliases',[]],...Object.entries(fields)])
}

export function moveField(text,from,to){
  const fields=front(text).fields, a=fields[from], b=fields[to]
  if(!a||!b||a===b)return text
  const part=text.slice(a.from,a.end)
  return from<to?
    text.slice(0,a.from)+text.slice(a.end,b.end)+part+text.slice(b.end):
    text.slice(0,b.from)+part+text.slice(b.from,a.from)+text.slice(a.end)
}

export function documentTags(text,meta=front(text)){
  const tags=new Map()
  function add(raw){
    const tag=String(raw).trim().replace(/^#/,'')
    if(tag&&!tags.has(tag.toLowerCase()))tags.set(tag.toLowerCase(),tag)
  }
  const value=meta.fields.find(f=>f.key==='tags')?.value
  if(value!=null)[value].flat().forEach(add)
  let fence=''
  for(const line of text.slice(meta.end).split('\n')){
    const trim=line.trimStart()
    if(fence){if(trim.startsWith(fence))fence='';continue}
    if(/^(?:```|~~~)/.test(trim)){fence=trim.slice(0,3);continue}
    if(/^(?:    |\t)/.test(line))continue
    const prose=line.replace(/`+[^`]*`+|\[\[[^\]]*\]\]|\]\([^)]*\)/g,' ')
    for(const m of prose.matchAll(/(?:^|[\s(,;>])#([\p{L}\p{N}_/-]+)/gu))add(m[1])
  }
  return tags
}
export function meetingFields(text){
  const meta=front(text)
  if(meta.error||!documentTags(text,meta).has('встреча'))return text
  const keys=new Set(meta.fields.map(f=>f.key.toLowerCase()))
  return addFields(text,[['Дата',''],['Участники',[]],['Проект',''],['Решения',[]]]
    .filter(([k])=>!keys.has(k.toLowerCase())&&!(k==='Дата'&&keys.has('дата встречи'))))
}
