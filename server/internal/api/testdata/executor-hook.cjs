// Запускается только в изолированном тесте. Для остальных процессов всегда пустой ответ.
const fs=require('node:fs'),cp=require('node:child_process')
const input=fs.readFileSync(0,'utf8')
const home=process.env.TEST_STATION_HOME
if(!home)console.log('{}')
else{
 const result=cp.execFileSync('/semaagent',['-home',home,'-hook','executor-stop','-agent',process.env.TEST_CLIENT],{input,encoding:'utf8'})
 fs.appendFileSync('stop.log',(JSON.parse(result).decision||'finish')+'\n')
 process.stdout.write(result)
}
