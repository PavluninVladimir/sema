import {compileSema} from './sema_source.js'
import {readSema,preserveSema,dimensions,semaRemoval} from './sema_model.js'
import {legacySema} from './sema_legacy.js'

const ns='http://www.w3.org/2000/svg'
const bytes=value=>new TextEncoder().encode(value).length
const uid=prefix=>prefix+'-'+Array.from(crypto.getRandomValues(new Uint32Array(2))).join('-')
const isXML=raw=>raw.trimStart().startsWith('<')
export const semaSample=JSON.stringify({version:1,id:'sema-new',blocks:[
 {id:'a',text:'Источник',x:10,y:30},
 {id:'b',text:'Получатель',x:226,y:30}
],links:[{id:'a-b',from:'a',to:'b'}]})

const html=(tag,label='')=>{const el=document.createElement(tag);el.textContent=label;return el}
const svg=(tag,attrs={})=>{const el=document.createElementNS(ns,tag);for(const [k,v] of Object.entries(attrs))el.setAttribute(k,String(v));return el}

export function semaStorage(raw){
 const value=raw.trimStart()
 if(value.startsWith('{')){
   const data=JSON.parse(raw)
   if(Object.hasOwn(data,'source')){
     if(data.version!==1||typeof data.id!=='string'||!/^[\w-]{1,128}$/.test(data.id)||typeof data.source!=='string'||
        bytes(raw)>131072||Object.keys(data).some(key=>!['version','id','source'].includes(key)))
       throw Error('Некорректный JSON короткого описания.')
     return {id:data.id,source:data.source}
   }
   return {id:readSema(raw).id,source:null}
 }
 if(isXML(raw))return {id:null,source:null,legacy:true}
 return {id:null,source:raw}
}

async function parsed(raw){
 const state=semaStorage(raw)
 if(state.legacy)return {model:await legacySema(raw),state}
 if(state.source!==null){
   const model=await compileSema(state.source,state.id??'sema-preview')
   return {model:readSema(JSON.stringify(model)),state}
 }
 return {model:readSema(raw),state}
}

function bound(a,b){
 const [w,h]=dimensions(a),cx=a.x+w/2,cy=a.y+h/2,[bw,bh]=dimensions(b),dx=b.x+bw/2-cx,dy=b.y+bh/2-cy
 const u=Math.abs(dx*2/w),v=Math.abs(dy*2/h)
 const factor=a.shape==='oval'?Math.hypot(u,v):a.shape==='diamond'?u+v:Math.max(u,v)
 return [cx+dx/(factor||1),cy+dy/(factor||1)]
}
function lines(value,width){
 const limit=Math.max(5,Math.floor(width/8)),out=[]
 for(const line of String(value).split('\n')){
   let row=''
   for(const word of line.split(/\s+/).filter(Boolean)){
     if(row&&Array.from(row+word).length+1>limit)out.push(row),row=''
     if(row)row+=' '
     for(const c of word){if(Array.from(row).length===limit)out.push(row),row='';row+=c}
   }
   if(row)out.push(row)
 }
 return out
}
function caption(layer,value,x,y,width){
 if(!value)return
 const rows=lines(value,width)
 const label=svg('text',{x,y:y-8*(rows.length-1),'text-anchor':'middle','dominant-baseline':'central',fill:'currentColor',stroke:'none'})
 for(let i=0;i<rows.length;i++){
   const line=svg('tspan',{x,dy:i?16:0})
   line.textContent=rows[i];label.append(line)
 }
 layer.append(label)
}
function shape(b,w,h,x=b.x,y=b.y){
 if(b.shape==='oval')return svg('ellipse',{cx:x+w/2,cy:y+h/2,rx:w/2,ry:h/2})
 if(b.shape==='diamond')return svg('polygon',{points:[[x+w/2,y],[x+w,y+h/2],[x+w/2,y+h],[x,y+h/2]].map(p=>p.join(',')).join(' ')})
 if(b.shape==='line')return svg('line',{x1:x,y1:y+h/2,x2:x+w,y2:y+h/2,fill:'none'})
 return svg('rect',{x,y,width:w,height:h,rx:b.shape==='frame'?0:7,fill:b.shape==='frame'?'none':'var(--wk-sema-fill,white)'})
}
export function renderSema(host,model,{selected=null,choose=null,zoom=1}={}){
 const byId=new Map(model.blocks.map(b=>[b.id,b]))
 let minX=0,minY=0,maxX=340,maxY=190
 function include(x,y){minX=Math.min(minX,x);minY=Math.min(minY,y);maxX=Math.max(maxX,x);maxY=Math.max(maxY,y)}
 const objects=[]
 for(const b of model.blocks){
   const [w,h]=dimensions(b)
   include(b.x,b.y);include(b.x+w,b.y+h)
   objects.push({order:b.order??Infinity,item:b,width:w,height:h})
 }
 for(const link of model.links){
   let points=link.points
   if(!points?.length){
     const a=byId.get(link.from),b=byId.get(link.to)
     if(!a||!b)continue
     points=[bound(a,b),bound(b,a)]
   }
   if(points.length<2)continue
   points.forEach(([x,y])=>include(x,y))
   objects.push({order:link.order??0,item:link,points})
 }
 const w=maxX-minX+56,h=maxY-minY+56
 const paper=svg('svg',{viewBox:[minX-28,minY-28,w,h].join(' '),width:w*zoom,height:h*zoom,role:'img','aria-label':'Схема Сёмы'})
 const markerId=uid('sema-arrow')
 const defs=svg('defs'),marker=svg('marker',{id:markerId,refX:9,refY:5,markerWidth:10,markerHeight:10,orient:'auto'})
 marker.append(svg('path',{d:'M0 1L9 5L0 9Z',fill:'#63758f'}));defs.append(marker);paper.append(defs)
 objects.sort((a,b)=>a.order===b.order?0:a.order<b.order?-1:1)
 for(const {item:b,width,height,points} of objects){
   const layer=svg('g',{stroke:b.id===selected?'#2456de':'#63758f','stroke-width':b.id===selected?2.5:1.55,fill:'none'})
   if(b.dashed)layer.setAttribute('stroke-dasharray','6 5')
   if(points){
     const route=points.map(p=>p.join(',')).join(' ')
     const line=svg('polyline',{points:route})
     if(b.arrow!==false)line.setAttribute('marker-end','url(#'+markerId+')')
     layer.append(line)
     if(choose)layer.append(svg('polyline',{points:route,stroke:'transparent','stroke-width':15,'pointer-events':'stroke'}))
     const a=points[0],z=points.at(-1)
     caption(layer,b.text,(a[0]+z[0])/2,(a[1]+z[1])/2-14,Math.max(170,Math.abs(a[0]-z[0])))
   }else if(b.shape==='lifeline'){
     const head=Math.min(height,b.header??48),tail=b.mirror?head:0
     layer.append(svg('line',{x1:b.x+width/2,y1:b.y+head,x2:b.x+width/2,y2:b.y+height-tail,'stroke-dasharray':'5 5'}))
     layer.append(shape(b,width,head));caption(layer,b.text,b.x+width/2,b.y+head/2,width-10)
     if(tail){layer.append(shape(b,width,tail,b.x,b.y+height-tail));caption(layer,b.text,b.x+width/2,b.y+height-tail/2,width-10)}
   }else{
     if(b.shape!=='text')layer.append(shape(b,width,height))
     if(b.shape==='text'&&choose)layer.append(svg('rect',{x:b.x,y:b.y,width,height,stroke:'none',fill:'transparent','pointer-events':'all'}))
     const frame=b.shape==='frame'
     caption(layer,b.text,b.x+(frame?25:width/2),b.y+(frame?10:height/2),frame?50:width-12)
   }
   if(choose){
     layer.setAttribute('role','button');layer.setAttribute('tabindex','0')
     layer.setAttribute('aria-label',b.text||b.id)
     layer.onclick=event=>{event.stopPropagation();choose(b.id)}
     layer.onkeydown=event=>{if(event.key==='Enter'||event.key===' '){event.preventDefault();choose(b.id)}}
   }
   paper.append(layer)
 }
 host.replaceChildren(paper)
}
export async function showSema(host,raw){
 const {model,state}=await parsed(raw)
 renderSema(host,model)
 return state
}

export function semaEditor(dialog,raw,limit,save){
 let current=raw,model=null,selected=null,linkFrom=null,zoom=1,generation=0,mode='scheme',storage=null
 const undo=[],redo=[]
 function button(parent,title,action){
   const b=html('button',title);b.type='button';b.onclick=action;parent.append(b);return b
 }
 const heading=html('header'), tools=html('nav'),viewport=html('div'),input=html('textarea'),status=html('span')
 heading.append(html('strong','Схема Сёмы'),status)
 status.setAttribute('role','status')
 viewport.className='wk-sema-scroll';input.setAttribute('aria-label','Исходный код схемы');input.spellcheck=false;input.hidden=true
 const scheme=button(heading,'Схема',()=>switchMode('scheme')),code=button(heading,'Код',()=>switchMode('code'))
 const previous=button(tools,'Отменить',()=>changeHistory(undo,redo))
 const next=button(tools,'Повторить',()=>changeHistory(redo,undo))
 const add=button(tools,'Добавить блок',()=>edit(d=>{
   let x=28,y=28
   while(d.blocks.some(b=>Math.abs(b.x-x)<170&&Math.abs(b.y-y)<75))y+=88
   selected=uid('block');d.blocks.push({id:selected,text:'Новый блок',x,y})
 }))
 const rename=html('input');rename.placeholder='Подпись объекта';rename.setAttribute('aria-label','Подпись объекта');tools.append(rename)
 rename.onchange=()=>edit(d=>{const item=[...d.blocks,...d.links].find(v=>v.id===selected);if(item)item.text=rename.value})
 const connect=button(tools,'Соединить блоки',()=>{linkFrom=linkFrom?null:selected;refresh()})
 const remove=button(tools,'Удалить',()=>{
   if(!model||storage?.source!==null||!selected)return
   try{
     const next=semaRemoval(model,selected),b=model.blocks.find(v=>v.id===selected)
     const linked=model.links.length-next.links.length
     const prompt=b?(linked?'Удалить блок и связанные с ним стрелки ('+linked+')?':'Удалить выбранный блок?'):'Удалить выбранную стрелку?'
     if(!window.confirm(prompt))return
     const candidate=validDraft(JSON.stringify(next)),checked=readSema(candidate)
     remember(current);current=candidate;model=checked;selected=linkFrom=null;status.textContent='';refresh()
   }catch(error){status.textContent=error.message}
 })
 const directions=[[0,-20,'↑'],[-20,0,'←'],[20,0,'→'],[0,20,'↓']].map(([x,y,title])=>button(tools,title,()=>edit(d=>{
   const b=d.blocks.find(v=>v.id===selected);if(!b)return
   const moved=new Set([b.id])
   for(let changed=true;changed;){changed=false;for(const child of d.blocks)if(moved.has(child.parent)&&!moved.has(child.id))moved.add(child.id),changed=true}
   for(const child of d.blocks)if(moved.has(child.id))child.x+=x,child.y+=y
   for(const link of d.links){
     if(!link.points?.length)continue
     if(moved.has(link.parent)||moved.has(link.from)&&moved.has(link.to))link.points=link.points.map(([a,b])=>[a+x,b+y])
     else if(moved.has(link.from))link.points[0]=[link.points[0][0]+x,link.points[0][1]+y]
     else if(moved.has(link.to)){const t=link.points.at(-1);link.points[link.points.length-1]=[t[0]+x,t[1]+y]}
   }
 })))
 button(tools,'−',()=>{zoom=Math.max(.4,zoom-.2);refresh()})
 button(tools,'100 %',()=>{zoom=1;refresh()})
 button(tools,'+',()=>{zoom=Math.min(3,zoom+.2);refresh()})
 button(heading,'Отмена',()=>dialog.close())
 const commit=button(heading,'Применить к странице',async()=>{
   try{
     if(mode==='code'&&!await stageCode())return
     if(bytes(current)>limit)throw Error('Схема превышает лимит документа.')
     if(storage?.legacy)return
     save(current)
   }catch(error){status.textContent=error.message}
 })
 commit.className='wk-primary'
 dialog.append(heading,tools,input,viewport)
 function validDraft(candidate){if(bytes(candidate)>limit)throw Error('Схема превышает лимит документа.');return candidate}
 async function load(value){
   const token=++generation
   commit.disabled=true
   try{
     const ready=await parsed(value)
     if(token!==generation)return
     storage=ready.state;model=ready.model
     status.textContent=storage.legacy?'Старый исходник доступен для чтения.':storage.source!==null?'Правки этой схемы вносятся в её коротком описании.':''
     refresh()
   }catch(error){
     if(token!==generation)return
     model=null
     viewport.replaceChildren()
     status.textContent=error.message||'Не удалось построить предпросмотр.'
     refresh()
   }
 }
 function refresh(){
   const visual=model&&!storage?.legacy&&storage?.source===null&&mode==='scheme'
   tools.hidden=!visual && !model
   previous.disabled=!undo.length||!visual;next.disabled=!redo.length||!visual
   add.disabled=!visual
   const b=model?.blocks.find(v=>v.id===selected),item=b??model?.links.find(v=>v.id===selected)
   rename.disabled=remove.disabled=!visual||!item;rename.value=item?.text??''
   connect.disabled=!visual||!b;connect.setAttribute('aria-pressed',String(!!linkFrom))
   directions.forEach(button=>button.disabled=!visual||!b||b.moveable===false)
   scheme.setAttribute('aria-pressed',String(mode==='scheme'));code.setAttribute('aria-pressed',String(mode==='code'))
   commit.disabled=!model||!!storage?.legacy
   if(model)renderSema(viewport,model,{selected,zoom,choose:visual?choose:null})
 }
 function choose(id){
   if(linkFrom&&id!==linkFrom&&model.blocks.some(b=>b.id===id)){
     const from=linkFrom;linkFrom=null
     edit(d=>{selected=uid('link');d.links.push({id:selected,from,to:id})});return
   }
   selected=id;refresh()
 }
 function remember(value){undo.push(value);if(undo.length>40)undo.shift();redo.length=0}
 function edit(action){
   if(!model||storage?.legacy||storage?.source!==null)return
   const next=structuredClone(model)
   try{
     action(next)
     const candidate=validDraft(JSON.stringify(next))
     const checked=readSema(candidate)
     preserveSema(model,checked)
     remember(current);current=candidate;model=checked;status.textContent='';refresh()
   }catch(error){status.textContent=error.message}
 }
 function changeHistory(from,to){
   if(!from.length)return
   to.push(current);current=from.pop();selected=linkFrom=null;load(current)
 }
 async function stageCode(){
   if(storage?.legacy||input.readOnly)return false
   const value=input.value
   let candidate=value
   try{
     if(storage?.source!=null||!value.trimStart().startsWith('{')){
       const id=storage?.id??model?.id??uid('sema')
       candidate=JSON.stringify({version:1,id,source:value})
     }
     validDraft(candidate)
     const ready=await parsed(candidate)
     if(input.value!==value||!dialog.open)return false
     if(ready.state.legacy)throw Error('Старый XML доступен только для чтения.')
     if(storage?.id&&ready.state.id!==storage.id)throw Error('Сохраните идентификатор схемы.')
     if(model)preserveSema(model,ready.model)
     if(current!==candidate){remember(current);current=candidate}
     model=ready.model;storage=ready.state
     return true
   }catch(error){status.textContent=error.message;return false}
 }
 async function switchMode(next){
   if(next===mode)return
   if(next==='scheme'&&mode==='code'&&!input.readOnly&&!await stageCode())return
   mode=next;input.hidden=next!=='code'
   if(next==='code'){
     input.readOnly=!!storage?.legacy||isXML(current)
     input.value=storage?.source??current
     input.focus()
   }
   refresh()
 }
 let timer
 input.oninput=()=>{
   clearTimeout(timer)
   const token=++generation,value=input.value
   commit.disabled=true
   timer=setTimeout(async()=>{
     try{
       const candidate=storage?.source!=null||!value.trimStart().startsWith('{')?
         JSON.stringify({version:1,id:storage?.id??'sema-preview',source:value}):value
       const ready=await parsed(validDraft(candidate))
       if(token!==generation||mode!=='code')return
       if(ready.state.legacy)throw Error('Старый XML доступен только для чтения.')
       if(storage?.id&&ready.state.id!==storage.id)throw Error('Сохраните идентификатор схемы.')
       if(model)preserveSema(model,ready.model)
       renderSema(viewport,ready.model);status.textContent='';commit.disabled=false
     }catch(error){if(token===generation){status.textContent=error.message;commit.disabled=true}}
   },120)
 }
 dialog.addEventListener('close',()=>{generation++;clearTimeout(timer)},{once:true})
 load(raw)
}
