import {editSnippets} from './snippets.js'
import {propertyBatch} from './property-batch.js'
import {canvas,atOffset,processJump,processKey} from './modules.js'
import {formats,language,insertion,readDiagrams,removeDiagramBlock,openDiagram} from './diagrams.js'
import {taskPositions,wordCount} from './markers.js'
import {remember,recover} from './drafts.js'
import {EditorView,lineNumbers,highlightActiveLineGutter,keymap,drawSelection} from '@codemirror/view'
import {EditorState,Compartment} from '@codemirror/state'
import {markdown,markdownLanguage,markdownKeymap} from '@codemirror/lang-markdown'
import {defaultKeymap,history,historyKeymap,indentWithTab} from '@codemirror/commands'
import {autocompletion,closeBrackets,closeBracketsKeymap} from '@codemirror/autocomplete'
import {syntaxHighlighting,defaultHighlightStyle,syntaxTree} from '@codemirror/language'
import {mode,live,setMode} from './live.js'
import {documentTags,meetingFields,moveField,front,editField,addFields,kinds,templates,template} from './properties.js'

function el(tag,txt='',cls=''){
 const e=document.createElement(tag);e.className=cls;e.textContent=txt;return e
}
function btn(label,click){
 const e=el('button',label,'wk-button');e.type='button';e.onclick=click;return e
}
function select(items,value,change){
 const e=el('select')
 for(const [k,v] of Object.entries(items))e.add(new Option(v,k))
 e.value=value;e.onchange=()=>change(e.value);return e
}
function date(value){return value?new Date(value*1000).toLocaleString('ru-RU',{dateStyle:'short',timeStyle:'short'}):'Неизвестно'}
function panel(host,p,get,apply,pages,showTag){
 const current=get()
 const text=current.slice(0,front(current).end), meta=front(current)
 // Обработчик свойства может пережить несколько правок в тексте.
 const commit=apply && (header=>{
   const live=get()
   if(!live.startsWith(text)||front(live).end!==text.length)return
   apply(header+live.slice(text.length))
 })
 host.replaceChildren()
 const summary=el('summary','Свойства')
 host.append(summary)
 const row=(key,...vals)=>{
   const r=el('div','','wk-property')
   r.append(typeof key==='string'?el('span',key):key,...vals);host.append(r);return r
 }
 row('Создано',el('time',p.Version?date(p.Created):'При сохранении'))
 row('Изменено',el('time',date(p.Updated)))
 const type=meta.fields.find(f=>f.key==='Тип')?.value||'Заметка'
 summary.append(el('span',type))
 for(const tag of documentTags(current).values()){
   const chip=btn('#'+tag,e=>{e.preventDefault();e.stopPropagation();showTag(tag)})
   chip.classList.add('wk-tag')
   summary.append(chip)
 }
 if(meta.error){host.append(el('p','Проверьте свойства в исходном тексте'));return}
 if(commit){
   const choices=Object.assign(Object.create(null),templates)
   for(const x of pages)if(x.Properties?.['Шаблон']?.[0]==='true'&&x.Project===p.Project){
     choices[x.Title]=Object.fromEntries(Object.entries(x.Properties).filter(([k])=>!['Шаблон','Тип','tags','aliases'].includes(k)).map(([k,v])=>[k,x.PropertyTypes?.[k]==='list'?v:x.PropertyTypes?.[k]==='checkbox'?v[0].toLowerCase()==='true':x.PropertyTypes?.[k]==='number'?Number(v[0]):v[0]]))
   }
   const types=Object.fromEntries([...new Set([...Object.keys(choices),type])].map(k=>[k,k]))
   row('Тип',select(types,type,t=>commit(template(text,t,choices[t]))))
   if(!meta.fields.some(f=>f.key==='Шаблон'))row('Шаблон',btn('Использовать как шаблон',()=>commit(addFields(text,[['Шаблон',true]]))))
 }
 for(const [i,f] of meta.fields.entries()){
   if(commit && f.key==='Тип')continue
   const values=Array.isArray(f.value)?f.value:[f.value]
   if(!commit||f.value===null){row(f.key,el('span',f.value===null?'В исходном тексте':values.join(' · ')));continue}
   const name=el('input');name.value=f.key;name.setAttribute('aria-label','Имя свойства')
   name.onchange=()=>{
     const k=name.value.trim()
     if(!k||meta.fields.some(x=>x.key===k)){name.value=f.key;return}
     commit(text.slice(0,f.from)+JSON.stringify(k)+text.slice(f.keyEnd))
   }
   const input=el('input')
   input.setAttribute('aria-label',f.key)
   const kind=select(kinds,f.kind,k=>{
     const v=values.join(', ')
     if((k==='number'&&!Number.isFinite(Number(v)))||(k==='checkbox'&&!/^(true|false)?$/.test(v))){kind.value=f.kind;return}
     input.type=['tags','list'].includes(k)?'text':k
     input.checked=v==='true';if(k!=='checkbox')input.value=v
     input.focus()
     if(k==='checkbox'||k==='list'||k==='tags'||k==='text'||k==='number'&&v!=='')input.onchange()
   })
   kind.setAttribute('aria-label','Тип свойства '+f.key)
   input.type=['tags','list'].includes(f.kind)?'text':f.kind
   input.step='any';input.checked=f.value===true
   if(input.type!=='checkbox')input.value=values.join(', ')
   input.onchange=()=>{
     const v=input.value
     const value=kind.value==='checkbox'?input.checked:kind.value==='number'&&v!==''?Number(v):
       ['tags','list'].includes(kind.value)?[...new Set(v.split(',').map(x=>x.trim()).filter(Boolean))]:v
     commit(editField(text,f,value))
   }
   input.onkeydown=e=>{if(e.key==='Escape'){input.value=values.join(', ');input.blur()}if(e.key==='Enter')input.blur()}
   const remove=btn('×',()=>commit(text.slice(0,f.from)+text.slice(f.end)))
   remove.title='Удалить '+f.key
   const up=btn('⠿',()=>{if(i>0)commit(moveField(text,i,i-1))})
   up.draggable=true
   up.title='Перетащите для сортировки · ↑ или ↓ для перемещения'
   up.setAttribute('aria-label','Переместить '+f.key)
   const line=row(name,input,kind,up,remove)
   up.onkeydown=e=>{
     if(e.key!=='ArrowUp'&&e.key!=='ArrowDown')return
     e.preventDefault()
     const target=i+(e.key==='ArrowDown'?1:-1)
     commit(moveField(text,i,target))
     host.querySelectorAll('button[draggable=true]')[target]?.focus()
   }
   up.ondragstart=e=>{host.dragIndex=i;e.dataTransfer.setData('text/plain',f.key);e.dataTransfer.effectAllowed='move'}
   up.ondragend=()=>{delete host.dragIndex}
   line.ondragover=e=>{if(Number.isInteger(host.dragIndex)){e.preventDefault();line.classList.add('wk-drop')}}
   line.ondragleave=()=>line.classList.remove('wk-drop')
   line.ondrop=e=>{
     if(!Number.isInteger(host.dragIndex))return
     e.preventDefault();line.classList.remove('wk-drop')
     const from=host.dragIndex;delete host.dragIndex
     commit(moveField(text,from,i))
   }
 }
 if(!commit)return
 const name=el('input'); name.placeholder='Новое свойство';name.setAttribute('aria-label',name.placeholder)
 const kind=select(kinds,'text',()=>{})
 const add=()=>{
   const k=name.value.trim()
   if(!k||meta.fields.some(f=>f.key===k)){name.focus();return}
   if(kind.value==='date'||kind.value==='datetime-local'){
     const v=el('input');v.type=kind.value
     v.onchange=()=>{if(v.value)commit(addFields(text,[[k,v.value]]))}
     row(k,v);v.focus();return
   }
   commit(addFields(text,[[k,({checkbox:false,number:0,list:[],tags:[]})[kind.value]??'']]))
 }
 name.onkeydown=e=>{if(e.key==='Enter')add()}
 row(name,kind,btn('Добавить',add))
}
function mount({page,bar,p,pages,title,changed,open,screen,showTag,processes=[],jump,back}){
 const props=el('details','','wk-properties'),host=el('div','','wk-source')
 props.open=!p.Version
 page.append(title,props,host)
 let meetingTimer,display='live',last='live',numbers=false
 const read=new Compartment(),gutter=new Compartment()
 const refresh=()=>panel(props,p,()=>view.state.doc.toString(),display==='read'?null:update,pages,showTag)
 const update=text=>{
   const old=view.state.doc.toString()
   if(old===text)return
   const a=front(old).end,b=front(text).end
   view.dispatch({changes:old.slice(a)===text.slice(b)?{from:0,to:a,insert:text.slice(0,b)}:{from:0,to:old.length,insert:text}})
   refresh()
 }
 const switchTo=next=>{
   display=next
   if(next!=='read')last=next
   props.hidden=next==='source';title.readOnly=next==='read'
   toggle.textContent=next==='read'?'Изменить':'Читать'
   source.textContent=next==='source'?'Оформление':'Исходник'
   source.hidden=diagram.hidden=next==='read'
   const end=front(view.state.doc.toString()).end
   view.dispatch({effects:[setMode.of(next),read.reconfigure(EditorState.readOnly.of(next==='read')),gutter.reconfigure(numbers&&next!=='read'?lineNumbers():[])],
   ...(next!=='source'&&view.state.selection.main.from<end?{selection:{anchor:end}}:{})})
   refresh();view.focus()
 }
 const toggle=btn('Читать',()=>switchTo(display==='read'?last:'read'))
 const source=btn('Исходник',()=>switchTo(display==='source'?'live':'source'))
 function option(icon,label,pressed,change){
   const button=btn(icon,()=>button.setAttribute('aria-pressed',String(change())))
   button.title=label
   button.setAttribute('aria-label',label)
   button.setAttribute('aria-pressed',String(pressed))
   return button
 }
 function visual(kind,pos,item){
   const body=view.state.doc.toString()
   canvas({page,p,body,kind,pos,item,processes,back,apply(change,target,own){
     if(!page.isConnected||view.state.doc.toString()!==body)return false
     if(!p.Version&&!title.value.trim())title.value=p.Title='Новая схема · '+formats.get(kind)
     if(display==='read')switchTo('live')
     view.dispatch({changes:change,selection:{anchor:change.from},scrollIntoView:true})
     switchTo('read')
     if(target)jump(target,own)
     return true
   }})
 }
 function insertDiagram(kind){
   if(!formats.has(kind)||display==='read')return
   const body=view.state.doc.toString()
   const pos=Math.max(front(body).end,view.state.selection.main.to)
   if(kind!=='mermaid')return visual(kind,pos)
   const change=insertion(body,pos,kind)
   if(change)view.dispatch(change)
   view.focus()
 }
 const diagram=select({'':'+ Схема',...Object.fromEntries(formats)},'',kind=>{
   diagram.value=''
   insertDiagram(kind)
 })
 diagram.setAttribute('aria-label','Вставить схему')
 bar.append(diagram,option('№','Номера строк',numbers,()=>{numbers=!numbers;switchTo(display);return numbers}),
   option('↔','Узкая колонка',false,()=>page.classList.toggle('wk-narrow')),source,toggle)
 const wrap=(key,l,r=l)=>({key,run:v=>{
   if(v.state.readOnly)return false
   const {from,to}=v.state.selection.main
   v.dispatch({changes:{from,to,insert:l+v.state.sliceDoc(from,to)+r},selection:{anchor:from+l.length,head:to+l.length}})
   return true
 }})
 const complete=ctx=>{
   let n=syntaxTree(ctx.state).resolveInner(ctx.pos,-1)
   while(n){if(['FencedCode','CodeBlock','InlineCode'].includes(n.name))return null;n=n.parent}
   const m=ctx.matchBefore(/\[\[[^\]\n]*|#[\p{L}\d_/-]*/u)
   if(!m)return null
   const local=pages.filter(x=>x.Project===p.Project)
   const tags=m.text.startsWith('#')
   if(tags&&(m.from<front(ctx.state.doc.toString()).end||m.from&&!/[\s(,;>]/.test(ctx.state.sliceDoc(m.from-1,m.from))))return null
   const names=tags?[...new Map(local.flatMap(x=>x.Properties?.tags||[]).map(t=>[t.toLowerCase(),t])).values()]:local.flatMap(x=>[x.Title,...(x.Properties?.aliases||[])])
   return {from:m.from+(tags?1:2),options:[...new Set(names)].map(label=>({label,apply:tags?label:label+(ctx.state.sliceDoc(ctx.pos,ctx.pos+2)===']]'?'':']]')}))}
 }
 const view=new EditorView({parent:host,doc:p.Body,selection:{anchor:front(p.Body.replace(/\r\n/g,'\n')).end},extensions:[
  mode,live,read.of([]),gutter.of(numbers?lineNumbers():[]),highlightActiveLineGutter(),EditorView.lineWrapping,history(),drawSelection(),
  markdown({base:markdownLanguage}),syntaxHighlighting(defaultHighlightStyle),closeBrackets(),autocompletion({override:[complete]}),
  EditorView.contentAttributes.of({'aria-label':'Содержание'}),
  keymap.of([wrap('Mod-b','**'),wrap('Mod-i','*'),wrap('Mod-k','[[',']]'),{key:'Mod-e',run:()=>{toggle.click();return true}},
    {key:'Escape',run:()=>{if(!screen.classList.contains('wk-expanded'))return false;bar.querySelector('[aria-label="Вернуть панели"]')?.click();return true}},
    ...markdownKeymap,...closeBracketsKeymap,indentWithTab,...historyKeymap,...defaultKeymap]),
  EditorView.domEventHandlers({click:(event,v)=>{
   if(!event.target.closest('.wk-link')||!(display==='read'||event.metaKey||event.ctrlKey))return false
   const pos=v.posAtDOM(event.target),line=v.state.doc.lineAt(pos)
   for(const m of line.text.matchAll(/\[\[([^\]]+)\]\]/g)){
     if(pos<line.from+m.index||pos>line.from+m.index+m[0].length)continue
     const name=m[1].split(/[|#]/)[0], candidates=pages.filter(x=>x.Project===p.Project&&(x.Title===name||x.Properties?.aliases?.includes(name)))
     if(candidates.length===1)open(candidates[0],m[1].split("|")[0].split("#")[1])
   }return true
  }}),
  EditorView.updateListener.of(u=>{if(u.docChanged){
    const old=p.Body;p.Body=u.state.doc.toString()
    const before=documentTags(old),after=documentTags(p.Body)
    if(!before.has('встреча')&&after.has('встреча')){
      clearTimeout(meetingTimer)
      meetingTimer=setTimeout(()=>{
        const next=meetingFields(p.Body)
        if(next!==p.Body){props.open=true;update(next)}
      },350)
    }
    if([...before.values()].join(' ')!==[...after.values()].join(' '))queueMicrotask(refresh)
    changed()
    if(display!=='source'&&old.slice(0,front(old).end)!==p.Body.slice(0,front(p.Body).end))queueMicrotask(refresh)
  }})
 ]})
 refresh()
 title.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();view.focus()}}
 const editDiagram=item=>{
   if(item.kind!=='mermaid')return visual(item.kind,item.from,item)
   openDiagram(page,item,()=>view.state.doc.toString(),change=>{
     if(display==='read')switchTo('live')
     view.dispatch({changes:change,selection:{anchor:change.from},scrollIntoView:true})
     switchTo('read')
   })
 }
 function deleteDiagram(item){
   const change=removeDiagramBlock(view.state.doc.toString(),item)
   if(!change||!window.confirm('Удалить выбранную схему из документа?'))return false
   if(display==='read')switchTo('live')
   view.dispatch({changes:change,selection:{anchor:change.from},scrollIntoView:true})
   return true
 }
 host.addEventListener('wiki-edit-diagram',event=>editDiagram(event.detail))
 return {focus:()=>view.focus(),insertDiagram,editDiagram,deleteDiagram,refresh,restore:update,destroy:()=>{page.querySelector('dialog.wk-canvas')?.close();clearTimeout(meetingTimer);view.destroy()}}
}
window.SemaWiki={editSnippets,propertyBatch,formats,language,atOffset,processJump,processKey,readDiagrams,taskPositions,wordCount,mount,remember,recover,read:(host,p,showTag)=>panel(host,p,()=>p.Body,null,[],showTag),front}
