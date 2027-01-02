const prefix='wiki.draft.'
const valid=id=>/^[A-Z2-7]{26}$/.test(id)
export function remember(storage,screen,page,keep) {
  const {ID,Version,Body,Title,Parent,Project,Favorite}=page
  if(!valid(ID))return
  const key=prefix+ID
  if(!keep || (!Version && !Title.trim() && !Body.trim()))storage.removeItem(key)
  else storage.setItem(key,JSON.stringify({ID,Version,Body,Title,Parent,Project,Favorite,screen,time:Date.now()}))
}
export function recover(storage,screen,page,pages) {
  const keys=page.Version?[prefix+page.ID]:Object.keys(storage).filter(k=>k.startsWith(prefix))
  let latest
  for(const key of keys){
    let d
    try {d=JSON.parse(storage.getItem(key))}catch{continue}
    if(!d||typeof d.Body!=='string'||typeof d.Title!=='string')continue
    if(!page.Version){
      if(d.Version!==0||d.screen!==screen||!valid(d.ID)||prefix+d.ID!==key||pages.some(p=>p.ID===d.ID))continue
    }else if(['Body','Title','Project','Parent','Favorite'].every(k=>page[k]===d[k]))continue
    if(!latest||d.time>latest.time)latest=d
  }
  return latest
}
