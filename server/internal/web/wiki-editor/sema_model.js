const shapes = new Set(['rectangle','diamond','oval','text','frame','lifeline','line'])
const blockKeys = new Set(['id','text','x','y','shape','width','height','header','mirror','dashed','moveable','parent','order'])
const linkKeys = new Set(['id','from','to','text','points','arrow','dashed','parent','order'])
const id = value => typeof value === 'string' && /^[a-zA-Z0-9_-]{1,128}$/.test(value)
const finite = value => typeof value === 'number' && Number.isFinite(value)
const coordinate = value => finite(value) && Math.abs(value) <= 20000
const optional = (value, check) => value === undefined || value === null || check(value)
const flag = value => value === undefined || typeof value === 'boolean'
const text = value => typeof value === 'string' && Array.from(value).length <= 500 && !/[\x00-\x08\x0b-\x1f\x7f-\x9f]/.test(value)
const size = value => optional(value, x => finite(x) && x >= 1 && x <= 12000)
const order = value => optional(value, x => Number.isInteger(x) && x >= 0 && x <= 10000)
const keys = (value, allowed) => value && typeof value === 'object' && !Array.isArray(value) && Object.keys(value).every(key => allowed.has(key))
const problem = message => { throw Error(message) }

export function dimensions(block){
 const shape=block.shape||'rectangle'
 return [block.width??156,block.height??({rectangle:60,diamond:96,oval:64}[shape]??48)]
}

export function readSema(raw){
 if(new TextEncoder().encode(raw).length>131072)problem('JSON схемы превышает 128 КиБ.')
 let diagram
 try{diagram=JSON.parse(raw)}catch{problem('Неверный JSON схемы Сёмы.')}
 if(!keys(diagram,new Set(['version','id','blocks','links'])) || diagram.version!==1 || !id(diagram.id) ||
    !Array.isArray(diagram.blocks) || diagram.blocks.length>700 || !Array.isArray(diagram.links) || diagram.links.length>700)
   problem('Проверьте версию, идентификатор и состав схемы Сёмы.')
 const byId=new Map(), ids=new Set(), pairs=new Set()
 let loX=Infinity,loY=Infinity,hiX=-Infinity,hiY=-Infinity
 function include(x,y){loX=Math.min(loX,x);loY=Math.min(loY,y);hiX=Math.max(hiX,x);hiY=Math.max(hiY,y)}
 function identify(item){if(!id(item.id)||ids.has(item.id))problem('У каждого объекта должен быть уникальный идентификатор.');ids.add(item.id)}
 for(const block of diagram.blocks){
   if(!keys(block,blockKeys)||!text(block.text)||!coordinate(block.x)||!coordinate(block.y)||
      !(block.shape===undefined||shapes.has(block.shape))||![block.width,block.height,block.header].every(size)||
      ![block.mirror,block.dashed,block.moveable].every(flag)||!optional(block.parent,id)||!order(block.order))
     problem('Проверьте подпись, форму, геометрию и положение блока.')
   identify(block)
   const [w,h]=dimensions(block)
   if(!coordinate(block.x+w)||!coordinate(block.y+h))problem('Блок выходит за границы холста.')
   include(block.x,block.y);include(block.x+w,block.y+h);byId.set(block.id,block)
 }
 for(const block of diagram.blocks){
   const visited=new Set([block.id])
   for(let p=block.parent;p;p=byId.get(p).parent){
     if(!byId.has(p)||visited.has(p)||visited.size>64)problem('У блока отсутствует родитель или образовался цикл вложенности.')
     visited.add(p)
   }
 }
 for(const link of diagram.links){
   if(!keys(link,linkKeys)||!(link.text===undefined||text(link.text))||![link.arrow,link.dashed].every(flag)||
      ![link.from,link.to,link.parent].every(ref=>optional(ref,v=>id(v)&&byId.has(v)))||!order(link.order)||
      !(link.points===undefined||Array.isArray(link.points)&&link.points.length<=128&&link.points.every(p=>Array.isArray(p)&&p.length===2&&p.every(coordinate))))
     problem('Проверьте подпись, ссылки и точки стрелки.')
   identify(link)
   if(!link.points?.length){
     const key=link.from+'\n'+link.to
     if(!link.from||!link.to||link.from===link.to||pairs.has(key))problem('Укажите два разных связанных блока или явный маршрут стрелки.')
     pairs.add(key)
   }else{
     if(link.points.length<2)problem('У явного маршрута должно быть не меньше двух точек.')
     for(const [x,y] of link.points)include(x,y)
   }
 }
 if(Math.max(hiX-loX,hiY-loY)>23960)problem('Размах схемы превышает допустимый размер холста.')
 return diagram
}
export function preserveSema(before,after){
 if(before.id!==after.id)problem('Сохраните идентификатор схемы.')
 const blocks=new Set(after.blocks.map(v=>v.id)),links=new Set(after.links.map(v=>v.id))
 if(before.blocks.some(v=>!blocks.has(v.id))||before.links.some(v=>!links.has(v.id)))
   problem('Сохраните идентификаторы существующих объектов и связей.')
}

export function semaRemoval(diagram,id){
 const block=diagram.blocks.find(item=>item.id===id),link=diagram.links.find(item=>item.id===id)
 if(!block&&!link)problem('Выбранный объект изменился.')
 if(!block)return {...diagram,links:diagram.links.filter(item=>item.id!==id)}
 if(diagram.blocks.some(item=>item.parent===id))problem('Сначала переместите вложенные блоки.')
 return {...diagram,
   blocks:diagram.blocks.filter(item=>item.id!==id),
   links:diagram.links.filter(item=>![item.from,item.to,item.parent].includes(id)),
 }
}
