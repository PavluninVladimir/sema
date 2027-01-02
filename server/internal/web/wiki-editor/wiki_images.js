const maxBytes=8*1024*1024
export const imagePageBytes=16*1024*1024
export const imagePageCount=24
const maxSide=8192
const maxPixels=12000000
const base64='ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/'

function pngSize(data){
 if(data.length<33||![137,80,78,71,13,10,26,10,0,0,0,13,73,72,68,82].every((v,i)=>data.charCodeAt(i)===v))return null
 const uint32=i=>(data.charCodeAt(i)<<24|data.charCodeAt(i+1)<<16|data.charCodeAt(i+2)<<8|data.charCodeAt(i+3))>>>0
 return [uint32(16),uint32(20)]
}
function jpegSize(data){
 const u8=i=>data.charCodeAt(i),u16=i=>u8(i)*256+u8(i+1)
 if(u8(0)!==255||u8(1)!==216)return null
 for(let i=2;i+4<=data.length;){
   if(u8(i++)!==255)return null
   while(u8(i)===255)i++
   const marker=u8(i++)
   if(marker===217||marker===218||marker===0)return null
   if(marker===1||marker>=208&&marker<=215)continue
   const size=u16(i)
   if(!Number.isFinite(size)||size<2||i+size>data.length)return null
   if(marker>=192&&marker<=207&&![196,200,204].includes(marker))
     return size>=8?[u16(i+5),u16(i+3)]:null
   i+=size
 }
 return null
}

export function wikiImageURL(url,remaining=imagePageBytes){
 if(typeof url!=='string')return null
 if(url.startsWith('<')&&url.endsWith('>'))url=url.slice(1,-1)
 const cut=url.indexOf(','),header=url.slice(0,cut).toLowerCase(),mime=header==='data:image/png;base64'?'png':header==='data:image/jpeg;base64'?'jpeg':null
 if(!mime)return null
 const payload=url.slice(cut+1),limit=Math.min(remaining,maxBytes)
 if(!payload.length||limit<=0||payload.length>Math.ceil(limit/3)*4||payload.length%4||!/^[A-Za-z0-9+/]*={0,2}$/.test(payload))return null
 const padding=payload.endsWith('==')?2:payload.endsWith('=')?1:0
 if(padding && (base64.indexOf(payload.at(-1-padding))& (padding===2?15:3)))return null
 let data
 try{data=atob(payload)}catch{return null}
 if(data.length>limit)return null
 const shape=mime==='png'?pngSize(data):jpegSize(data)
 if(!shape)return null
 const [width,height]=shape
 if(width<1||height<1||width>maxSide||height>maxSide||width*height>maxPixels)return null
 return {src:header+','+payload,width,height,size:data.length}
}
