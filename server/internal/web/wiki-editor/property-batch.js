import {kinds} from './properties.js'

const reserved = new Set(['tags','aliases','Тип','Шаблон'])
export function projectKeys(pages,project) {
  const keys = new Map()
  for (const p of pages) {
    if (p.Project!==project) continue
    for (const [key,kind] of Object.entries(p.PropertyTypes||{})) {
      if (reserved.has(key) || !Object.hasOwn(kinds,kind)) continue
      if (!keys.has(key)) keys.set(key,new Set())
      keys.get(key).add(kind)
    }
  }
  return [...keys].sort(([a],[b])=>a.localeCompare(b,'ru'))
}

export function previewActions(plan) {
  return {
    apply: !!plan.Token && plan.Changed>0 && plan.Blocked===0,
    undo: !!plan.Undo
  }
}

function element(tag,text='') {
  const e=document.createElement(tag)
  e.textContent=text
  return e
}

function control(label,click) {
  const b=element('button',label)
  b.type='button'
  b.className='wk-button'
  b.onclick=click
  return b
}

export function propertyBatch(screen,data,projects,reload) {
  const host=screen.querySelector('#feed .column')||screen.querySelector('#feed')
  const pages=data.Pages||[]
  if (!host || !pages.some(p=>Object.keys(p.PropertyTypes||{}).some(k=>!reserved.has(k)))) return
  const box=element('details'), summary=element('summary','Изменить тип свойства в проекте')
  box.className='wk-properties'
  const controls=element('div'), status=element('p'), rows=element('div'), actions=element('div')
  status.setAttribute('role','status')
  actions.className='wk-tools'
  const field=label=>{
    const col=element('label'), select=element('select')
    col.className='wk-property'
    select.setAttribute('aria-label',label)
    col.append(element('span',label),select)
    controls.append(col)
    return select
  }
  const project=field('Проект'), key=field('Свойство'), kind=field('Новый тип')
  for (const [id,label] of projects) project.add(new Option(label,id))
  project.value=data.Project
  const preview=control('Предпросмотр',()=>request('preview'))
  controls.append(preview)
  box.append(summary,controls,status,rows,actions)
  host.prepend(box)
  let busy=false, changed=false
  const clear=()=>{
    rows.replaceChildren()
    actions.replaceChildren()
    status.textContent=key.value?'Изменятся только страницы выбранного проекта с этим свойством.':'В этом проекте нет доступных свойств.'
    preview.disabled=!key.value
  }
  function chooseProject(){
    key.replaceChildren()
    for (const [name,types] of projectKeys(pages,project.value)) {
      const current=[...types].map(t=>kinds[t]).join(', ')
      key.add(new Option(name+' · '+current,name))
    }
    key.disabled=kind.disabled=!key.value
    clear()
  }
  for(const [id,title] of Object.entries(kinds)) if (id!=='tags') kind.add(new Option(title,id))
  project.onchange=chooseProject
  key.onchange=kind.onchange=clear
  chooseProject()

  function offerUndo(token) {
    const undo=control('Отменить последнее изменение',()=>{
      if (!window.confirm('Восстановить предыдущие значения свойства «'+key.value+'» в проекте «'+project.selectedOptions[0].text+'»? В истории появятся новые версии.')) return
      request('undo',token)
    })
    actions.append(undo)
  }
  function render(plan){
    const choices=previewActions(plan)
    const pageRows=plan.Rows||[]
    status.textContent=plan.Blocked
      ? 'Нельзя применить изменения. Страниц с ошибками: '+plan.Blocked+'. Исправьте их и повторите предпросмотр.'
      : plan.Changed?'Страниц к изменению: '+plan.Changed+'. Проверьте значения перед подтверждением.':'Изменения не требуются.'
    for(const item of pageRows) {
      const row=element('div')
      const name=element('strong',item.Title)
      const compare=element('div')
      compare.className='wk-comparison'
      compare.append(element('pre',item.Before),element('pre',item.Problem|| (item.Before===item.After?'Без изменений':'→ '+item.After)))
      row.append(name,element('small',' · '+(kinds[item.Kind]||'Без типа')+' · версия '+item.Version),compare)
      if(item.Problem)row.className='wk-recovery'
      rows.append(row)
    }
    if(choices.apply){
      const apply=control('Подтвердить изменение · '+plan.Changed,()=>request('apply',plan.Token))
      apply.className='action primary'
      actions.append(apply)
    }
    if(choices.undo)offerUndo(plan.Undo)
    actions.append(control('Закрыть',()=>{box.open=false;clear()}))
  }
  async function request(action,token='') {
    if(busy)return
    busy=true
    for (const e of [project,key,kind,preview])e.disabled=true
    rows.replaceChildren()
    actions.replaceChildren()
    status.textContent=action==='preview'?'Проверяю значения…':'Сохраняю версии…'
    try {
      const response=await fetch('/api/pwa/wiki/property-type',{
        method:'POST',credentials:'same-origin',cache:'no-store',redirect:'error',
        headers:{'HX-Request':'true','Content-Type':'application/json'},
        body:JSON.stringify({Action:action,Project:project.value,Key:key.value,Kind:kind.value,Token:token,Confirm:action!=='preview'})
      })
      if(!response.ok){
        status.textContent=response.status===409?'Страницы изменились. Обновите список перед повторной попыткой.':'Не удалось выполнить операцию. Обновите список и проверьте доступ.'
        actions.append(control('Обновить список',reload))
        return
      }
      const result=await response.json()
      if(!screen.isConnected)return
      if(action==='preview')render(result)
      else {
        changed=true
        status.textContent=(action==='undo'?'Значения восстановлены.':'Тип свойства изменён.')+' Обновлено страниц: '+result.Changed+'.'
        if(result.Undo)offerUndo(result.Undo)
        actions.append(control('Готово',reload))
      }
    } catch {
      status.textContent='Не удалось получить ответ. Обновите список, чтобы проверить версии.'
      actions.append(control('Обновить список',reload))
    } finally {
      busy=false
      if(!changed)for(const e of [project,key,kind,preview])e.disabled=false
      if(changed&&!box.open)reload()
    }
  }
  box.ontoggle=()=>{if(!box.open&&changed&&!busy)reload()}
}
