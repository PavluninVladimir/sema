import {parseXML,expand} from './diagrams.js'

const xml=doc=>new XMLSerializer().serializeToString(doc)
const number=(node,name,fallback=0)=>Number(node.getAttribute(name))||fallback
const cellId=()=> 'sema-'+crypto.getRandomValues(new Uint32Array(3)).join('-')
function attrs(node,values){
 for(const [key,value] of Object.entries(values))node.setAttribute(key,value)
 return node
}
function svg(tag,values){
 return attrs(document.createElementNS('http://www.w3.org/2000/svg',tag),values)
}
export function geometry(x,y,w,h,style=''){
 const kind=/(^|;)(shape=)?ellipse(;|$)/.test(style)?'ellipse':/(^|;)(shape=)?rhombus(;|$)/.test(style)?'rhombus':'rect'
 return {x,y,w,h,cx:x+w/2,cy:y+h/2,kind}
}
export function boundary(a,b){
 const dx=b.cx-a.cx,dy=b.cy-a.cy
 const u=Math.abs(dx*2/a.w),v=Math.abs(dy*2/a.h)
 const scale=a.kind==='ellipse'?Math.hypot(u,v):a.kind==='rhombus'?u+v:Math.max(u,v)
 return [a.cx+dx/(scale||1),a.cy+dy/(scale||1)]
}
async function model(raw){
 const doc=parseXML(raw),outer=doc.documentElement
 if(!['mxGraphModel','mxfile'].includes(outer.localName))throw Error()
 const sheet=outer.localName==='mxfile'?outer.querySelector(':scope > diagram'):null
 if(sheet&&!sheet.firstElementChild){
   const code=sheet.textContent.trim()
   const inner=parseXML(code.startsWith('<')?code:await expand(code))
   sheet.replaceChildren(doc.importNode(inner.documentElement,true))
 }
 const root=(sheet?.firstElementChild||outer).querySelector(':scope > root')
 if(!root||!root.querySelector('mxCell[id="1"]'))throw Error()
 return {root,doc}
}

export function drawio(dialog,raw,title,limit,save){
 let doc,root,chosen,link,drag,zoom=1,dirty=false,original=raw,revision=0
 const undo=[],redo=[]
 function add(parent,tag,text){
   const el=document.createElement(tag)
   if(text)el.textContent=text
   parent.append(el)
   return el
 }
 function button(parent,text,action){
   const b=add(parent,'button',text)
   b.type='button';b.onclick=action
   return b
 }
 const header=add(dialog,'header')
 add(header,'strong','Схема · draw.io')
 const msg=add(header,'span')
 msg.setAttribute('role','status')
 const upload=add(header,'input')
 upload.type='file';upload.hidden=true;upload.accept='.drawio,.xml'
 button(header,'Импорт',()=>upload.click())
 button(header,'Скачать',()=>{
   const a=document.createElement('a')
   a.href=URL.createObjectURL(new Blob([source()],{type:'application/xml'}))
   a.download=(title||'Схема')+'.drawio';a.click()
   setTimeout(()=>URL.revokeObjectURL(a.href),30000)
 })
 button(header,'Отмена',()=>dialog.close())
 const commit=button(header,'Сохранить в Сёме',()=>{
   const body=source()
   if(new TextEncoder().encode(body).length>limit){msg.textContent='Схема превышает лимит документа';return}
   save(body)
 })
 commit.className='wk-primary'
 const tools=add(dialog,'nav')
 const previous=button(tools,'Отменить',()=>restore(undo,redo))
 const next=button(tools,'Повторить',()=>restore(redo,undo))
 for(const [name,style] of [['Прямоугольник','rounded=1;'],['Ромб','rhombus;'],['Эллипс','ellipse;']]){
   button(tools,'+ '+name,()=>{
     const x=Math.round(viewport.scrollLeft/zoom)+120,y=Math.round(viewport.scrollTop/zoom)+220
     let row=y
     while([...boxes.values()].some(b=>Math.abs(b.x-x)<155&&Math.abs(b.y-row)<80))row+=96
     create({vertex:1,value:name,style},{x,y:row,width:144,height:72})
     viewport.scrollTop=Math.max(viewport.scrollTop,(row+140)*zoom-viewport.clientHeight)
   })
 }
 const connect=button(tools,'Связать',()=>{
   link=link?null:chosen
   msg.textContent=link?'Выберите второй блок':''
   render()
 })
 const label=add(tools,'input')
 label.placeholder='Подпись';label.setAttribute('aria-label','Подпись элемента')
 label.onchange=()=>{
   if(!chosen||chosen.getAttribute('value')===label.value)return
   record();chosen.setAttribute('value',label.value);render()
 }
 label.onkeydown=e=>{if(e.key==='Enter')label.blur()}
 const remove=button(tools,'Удалить',()=>{
   if(!chosen)return
   record()
   for(const c of cells())if(['source','target'].some(k=>c.getAttribute(k)===chosen.id))c.remove()
   chosen.remove();chosen=link=null;render()
 })
 button(tools,'−',()=>{zoom=Math.max(.4,zoom-.2);render()})
 const reset=button(tools,'100 %',()=>{zoom=1;render()})
 button(tools,'+',()=>{zoom=Math.min(3,zoom+.2);render()})
 const viewport=add(dialog,'div')
 viewport.className='wk-draw-scroll'
 const paper=svg('svg',{'aria-label':'Холст схемы'})
 viewport.append(paper)
 const boxes=new Map()
 const cells=()=>[...root.children].filter(c=>c.localName==='mxCell')
 const source=()=>dirty?xml(doc):original
 function record(){
   undo.push(source());if(undo.length>40)undo.shift()
   redo.length=0;dirty=true
 }
 function restore(stack,to){
   if(!stack.length)return
   to.push(source());load(stack.pop())
 }
 function create(values,geometry){
   record()
   chosen=attrs(doc.createElement('mxCell'),{parent:1,id:cellId(),...values})
   chosen.append(attrs(doc.createElement('mxGeometry'),{as:'geometry',...geometry}))
   root.append(chosen);link=null;msg.textContent='';render()
 }
 function select(c){
   if(link&&link!==c&&boxes.has(c)){
     create({edge:1,source:link.id,target:c.id,style:'endArrow=classic;'},{relative:1})
     return
   }
   chosen=c;link=null;msg.textContent='';render()
 }
 function render(){
   const list=cells()
   boxes.clear()
   let w=1360,h=840
   for(const c of list){
     if(c.getAttribute('vertex')!=='1')continue
     const g=c.querySelector('mxGeometry')
     if(!g)continue
     const b=geometry(number(g,'x'),number(g,'y'),number(g,'width',120),number(g,'height',60),c.getAttribute('style')||'')
     boxes.set(c,b)
     w=Math.max(w,b.x+b.w+150);h=Math.max(h,b.y+b.h+150)
   }
   attrs(paper,{viewBox:'-64 -64 '+w+' '+h,width:w*zoom,height:h*zoom})
   paper.replaceChildren()
   const marker=svg('marker',{id:'wk-draw-tip',refX:9,refY:5,markerWidth:10,markerHeight:10,orient:'auto'})
   marker.append(svg('path',{d:'M0 1L9 5L0 9Z',fill:'#63758f'}))
   paper.append(marker)
   const byID=new Map([...boxes].map(([c,b])=>[c.id,b]))
   function group(c,x,y){
     const layer=svg('g',{stroke:c===chosen?'#2456de':'#63758f','stroke-width':c===chosen?2.5:1.6})
     const name=(c.getAttribute('value')||'').replace(/<[^>]*>/g,'')
     const text=svg('text',{x,y,stroke:'none',fill:'#1b3049','text-anchor':'middle','dominant-baseline':'central'})
     text.textContent=name
     layer.append(text);paper.append(layer)
     layer.onpointerdown=e=>{
       if(e.button!==0)return
       e.preventDefault()
       select(c)
       if(chosen===c&&boxes.has(c)){
         const b=boxes.get(c)
         drag={g:c.querySelector('mxGeometry'),x:e.clientX,y:e.clientY,b}
         paper.setPointerCapture(e.pointerId)
       }
     }
     return layer
   }
   for(const c of list){
     if(c.getAttribute('edge')!=='1')continue
     const a=byID.get(c.getAttribute('source')),b=byID.get(c.getAttribute('target'))
     if(!a||!b)continue
     const [x1,y1]=boundary(a,b),[x2,y2]=boundary(b,a)
     const layer=group(c,(x1+x2)/2,(y1+y2)/2-12)
     layer.prepend(svg('line',{x1,y1,x2,y2,'marker-end':'url(#wk-draw-tip)'}),svg('line',{x1,y1,x2,y2,stroke:'transparent','stroke-width':14}))
   }
   for(const [c,{x,y,w,h,cx,cy,kind}] of boxes){
     const shape=kind==='ellipse'?svg('ellipse',{cx,cy,rx:w/2,ry:h/2}):kind==='rhombus'?svg('polygon',{points:[cx,y,x+w,cy,cx,y+h,x,cy].join(' ')}):svg('rect',{x,y,width:w,height:h,rx:9})
     shape.setAttribute('fill',chosen===c?'#e7efff':'white')
     group(c,cx,cy).prepend(shape)
   }
   previous.disabled=!undo.length;next.disabled=!redo.length
   label.disabled=remove.disabled=!chosen
   label.value=chosen?.getAttribute('value')||''
   connect.disabled=!boxes.has(chosen)
   connect.setAttribute('aria-pressed',String(!!link))
   reset.textContent=Math.round(zoom*100)+' %'
 }
 paper.onpointermove=e=>{
   if(!drag)return
   const {x,y,b,g}=drag
   if(!drag.moved){
     if(Math.hypot(e.clientX-x,e.clientY-y)<3)return
     record();drag.moved=true
   }
   attrs(g,{x:Math.max(0,Math.round(b.x+(e.clientX-x)/zoom)),y:Math.max(0,Math.round(b.y+(e.clientY-y)/zoom))})
   render()
 }
 paper.onlostpointercapture=paper.onpointercancel=paper.onpointerup=()=>{drag=null}
 paper.onpointerdown=e=>{if(e.target===paper)select(null)}
 async function load(code,imported=false){
   const token=++revision
   commit.disabled=tools.inert=true
   try{
     const result=await model(code)
     if(token!==revision)return
     if(imported&&doc)record()
     doc=result.doc;root=result.root;original=code;dirty=false
     chosen=link=drag=null
     render()
     msg.textContent=doc.querySelectorAll('diagram').length>1?'Редактируется первый лист':''
   }catch{msg.textContent='Не удалось открыть схему. Можно скачать оригинал или импортировать файл.'}
   finally{if(token===revision)commit.disabled=tools.inert=!root}
 }
 upload.onchange=async()=>{
   const file=upload.files[0];upload.value=''
   if(!file)return
   if(file.size>limit){msg.textContent='Файл превышает лимит документа';return}
   await load(await file.text(),true)
 }
 load(raw)
}
