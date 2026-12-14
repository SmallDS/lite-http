'use strict'
const $ = s => document.querySelector(s)
const esc = v => String(v ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))
const date = t => new Date(t).toLocaleString('zh-CN',{hour12:false})
const iconPaths = {
 logo:'M5 4v15h9M19 4l-7 11',
 home:'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',
 site:'M2 12a10 10 0 1 0 20 0 10 10 0 1 0-20 0M2 12h20M12 2Q3 12 12 22Q21 12 12 2',
 certs:'M12 2 4 5v7q0 5 8 10 8-5 8-10V5z M8 12l3 3 5-6',
 dns:'M2 3h20v6H2z M2 15h20v6H2z M6 6h1 M6 18h1',
 logs:'M4 3h16v18H4z M8 8h8 M8 12h8 M8 16h4',
 settings:'M3 7h6m4 0h8M9 5h4v4H9z M3 17h11m4 0h3m-7-2h4v4h-4z',
 light:'M4 12a8 8 0 1 0 16 0 8 8 0 1 0-16 0M12 4v16M15 5v14M18 8v8',
 exit:'M10 3H4v18h6m-1-9h12m-5-5 5 5-5 5',
 copy:'M8 8h12v13H8z M15 5V3H3v13h2',
 plus:'M12 4v16M4 12h16', arrow:'M5 19 19 5M6 5h13v13',
}
const icon = key => `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${iconPaths[key]}"/></svg>`
const mark = `<span class="mark">${icon('logo')}</span>`
const pages = {home:'概览',site:'网站',certs:'证书',dns:'DNS',logs:'日志',settings:'设置'}
const preferred = matchMedia('(prefers-color-scheme: dark)')
let theme = localStorage.theme || 'system'
function applyTheme(){
 document.documentElement.dataset.theme = theme==='system' ? (preferred.matches?'dark':'light') : theme
}
preferred.onchange=applyTheme
applyTheme()
let data, cfg, certs, timer, activePEM
function toast(msg,error=false){
 const el=$('#notice')
 el.hidden=false
 el.className=error?'bad':''
 el.textContent=msg
 clearTimeout(timer)
 timer=setTimeout(()=>el.hidden=true,error?7000:3200)
}
async function api(path,body,raw=false){
 const options = {headers:{'X-Lite-Request':'1','X-CSRF-Token':data?.CSRF || ''}}
 if(body!==undefined){
  options.method='POST'
  options.body=body instanceof File?body:JSON.stringify(body)
  if(!(body instanceof File)) options.headers['Content-Type']='application/json'
 }
 const res=await fetch('/admin/api/'+path,options)
 if(res.status===401){login();throw Error('请登录')}
 if(raw&&res.ok)return res.text()
 const obj=await res.json().catch(()=>({Error:'请求失败，请检查文件大小及服务状态'}))
 if(!res.ok||obj.Error)throw Error(obj.Error)
 return obj
}
function header(page){
 return `<header><div class="wrap">
 <div class="between"><a class="brand" href="/admin/">${mark} Lite HTTP</a>
 <div class="row">${page?`<code class="muted desktop">GitHub #${cfg.Admin}</code>`:''}
 <button class="ghost icon" data-action="theme" title="切换主题" aria-label="切换主题">${icon('light')}</button>
 ${page?`<button class="ghost icon" data-action="logout" title="退出登录" aria-label="退出登录">${icon('exit')}</button>`:''}</div></div>
 ${page?`<nav>${Object.entries(pages).map(([k,title])=>`<a href="#${k}" ${k===page?'aria-current="page"':''}>${icon(k)}${title}</a>`).join('')}</nav>`:''}
 </div></header>`
}
const input=(label,name,value='',type='text',attrs='required')=>`<label>${label}<input type="${type}" name="${name}" value="${esc(value)}" ${attrs}></label>`
const button=(title='保存')=>`<div class="actions"><button class="primary">${title}</button></div>`
const oauthFields = (setup=false)=>`
 ${input('Client ID','ClientID',setup?'':cfg.ClientID)}
 ${input('Client Secret','Secret','','password','autocomplete="off" '+(setup?'required':'placeholder="留空保留原值"'))}
 <label>授权回调地址<div class="join"><input class="mono" name="Callback" type="url" required value="${esc(setup?location.origin+'/admin/callback':cfg.Callback)}">
 <button type="button" data-action="callback" aria-label="复制回调地址">${icon('copy')}</button></div></label>`
function login(){
 data=cfg=certs=null
 const setup=location.pathname==='/admin/setup'
 const failed=location.search.includes('failed')
 $('#app').innerHTML=header()+`<main class="auth"><section class="panel">
 ${setup?`<form id="setup" class="stack">
 <div class="between"><h1>初始化</h1><a href="https://github.com/settings/applications/new" rel="noreferrer" target="_blank">创建 OAuth App ↗</a></div>
 ${failed?'<p class="bad">授权失败，请在容器中重发令牌。</p>':''}
 ${input('初始化令牌','Token','','password','required autocomplete="off" placeholder="从容器日志获取"')}
 ${oauthFields(true)}
 <button class="primary">使用 GitHub 登录</button></form>`:
 `<form id="login" class="stack center">${mark}<h1>Lite HTTP</h1>
 ${failed?'<p class="bad">授权失败或账号不匹配</p>':''}
 <button class="primary">使用 GitHub 登录</button></form>`}
 </section></main>`
}
function badge(text,color='ok'){return `<span class="badge ${color}">${esc(text)}</span>`}
function fields(list,cls='grid'){
 return `<dl class="${cls}">${list.map(([k,v])=>`<div><dt>${k}</dt><dd>${v}</dd></div>`).join('')}</dl>`
}
const days=c=>Math.ceil((Date.parse(c.End)-Date.now())/86400000)
function status(c){
 if(days(c)<=0)return badge('已过期','bad')
 if(c.Failures)return badge('续期失败','bad')
 if(c.Staging)return badge('测试证书','warn')
 if(!c.Trusted)return badge('非公开信任','warn')
 if(days(c)<15)return badge('即将到期','warn')
 return badge('有效')
}
function table(){
 if(!certs.length)return `<div class="empty">${icon('certs')}暂无证书</div>`
 return `<table><thead><tr><th>域名</th><th>状态</th><th>到期日</th><th>来源</th><th></th></tr></thead><tbody>
 ${certs.map(c=>`<tr><td><a href="#certs/${c.ID}">${esc(c.Names[0])}</a> ${c.Names.length>1?'+'+(c.Names.length-1):''}</td>
 <td>${status(c)}</td><td>${date(c.End).split(' ')[0]}</td><td>${c.Method==='import'?'导入':c.Staging?'ACME 测试':'ACME'}</td>
 <td><a href="#certs/${c.ID}">详情</a></td></tr>`).join('')}</tbody></table>`
}
function logs(n=100){
 return data.Logs.slice(-n).reverse().map(line=>{
  let [t,...msg]=line.split(' ')
  return `<div class="record"><span class="${line.includes('失败')?'bad':''}">${esc(msg.join(' '))}</span><time>${date(t)}</time></div>`
 }).join('')
}
function overview(){
 const s=cfg.Site,c=cfg.Certs[s.Certificate]
 return `<section class="panel">
 ${fields([['Nginx',data.Running?badge('运行中'):badge('已停止','bad')],['网站域名',esc(s.Domain)||'未配置'],['访问协议',c?'HTTPS':'HTTP']],'metrics')}
 <div class="record"><span class="muted">已部署证书</span>${c?`<a href="#certs/${c.ID}">${esc(c.Names[0])} · ${date(c.End)} 到期</a>`:'未绑定'}</div>
 <div class="record"><span class="muted">下次检查</span><time>${date(cfg.Next)}</time></div>
 <div class="record"><span class="muted">最近续期</span>${esc(cfg.Last)||'暂无记录'}</div></section>
 <section class="panel"><div class="summary"><h2>证书</h2><a href="#certs">管理证书 →</a></div>${table()}</section>
 <section class="panel"><div class="summary"><h2>最近活动</h2><a href="#logs">全部日志 →</a></div>${logs(4)}</section>`
}
const option=(v,text,current)=>`<option value="${esc(v)}" ${current===v?'selected':''}>${esc(text)}</option>`
function site(){
 const s=cfg.Site
 return `<form id="site" class="panel"><div class="pad grid">
 ${input('域名','Domain',s.Domain,'text','placeholder="example.com"')}
 <label>访问协议与证书<select name="Certificate"><option value="">HTTP</option>
 ${certs.map(c=>option(c.ID,'HTTPS · '+c.Names[0]+(c.Staging?'（测试）':c.Trusted?'':'（非公开信任）'),s.Certificate)).join('')}</select></label>
 <label>网站模板<select name="Template">${option('day','晴昼',s.Template)}${option('night','月夜',s.Template)}${s.Template==='upload'?option('upload','自定义网站','upload'):''}</select></label>
 ${input('标题','Title',s.Title,'text','maxlength="200"')}
 <label class="wide">正文<textarea name="Content" rows="5">${esc(s.Content)}</textarea></label></div>${button('保存并部署')}</form>
 <form id="upload" class="panel"><div class="pad stack"><h2>自定义网站</h2>
 <label>ZIP 文件（最大 10 MiB，根目录需有 index.html，禁用脚本）<input type="file" name="File" accept=".zip" required></label></div>${button('上传并部署')}</form>`
}
function order(importing){
 return `<form class="panel" id="order"><div class="pad stack">
 ${input('域名','Names','','text','required placeholder="example.com, *.example.com"')}
 ${importing?`<input type="hidden" name="Method" value="import">
 <label>完整证书链<textarea rows="6" name="Fullchain" class="mono" placeholder="fullchain.pem" required></textarea></label>
 <label>私钥<textarea rows="6" name="Key" class="mono" placeholder="privkey.pem" required autocomplete="off" spellcheck="false"></textarea></label>`:
 `${input('联系邮箱','Email','','email')}
 <label>验证方式<select name="Method"><option value="http-01">HTTP-01 · 公网 80 端口</option><option value="dns-01">DNS-01 · Cloudflare（支持泛域名）</option></select></label>
 <label class="row"><input type="checkbox" name="Staging" checked>测试模式（Staging，浏览器不信任）</label>
 <label class="row"><input type="checkbox" name="Agree" required>同意 <a target="_blank" rel="noreferrer" href="https://letsencrypt.org/repository/">Let's Encrypt 服务协议</a></label>`}
 </div>${button(importing?'导入证书':'提交申请')}</form>`
}
function settings(){
 return `<form id="settings" class="panel"><div class="summary"><h2>GitHub OAuth</h2></div>
 <div class="pad grid">${oauthFields()}${input('会话时长（小时）','Hours',cfg.Hours,'number','required min="1" max="168"')}
 <p class="muted wide">更换回调地址时，请同步更新 GitHub OAuth App，并保留当前会话直至新地址登录成功。</p>
 <div class="wide">当前会话到期时间　${date(data.Until)}</div>
 </div>${button()}</form>
 <form id="restore" class="panel"><div class="pad stack"><h2>配置备份</h2>
 <label>恢复网站设置及会话时长（不含网站文件、证书或凭据）<input type="file" name="File" required accept=".json"></label></div>
 <div class="actions"><a class="btn" href="/admin/api/backup">导出配置</a><button class="primary">恢复配置</button></div></form>
 <p class="space muted">Lite HTTP　v${data.Version}</p>`
}
function dns(){
 return `<form id="dns" class="panel"><div class="summary"><h2>Cloudflare</h2>${data.DNS?badge('已配置'):badge('未配置','warn')}</div>
 <div class="pad stack">${input('API Token','Token','','password','autocomplete="off" required')}
 <p class="muted">仅为所需区域授权 Zone Read 和 DNS Edit。</p></div>
 <div class="actions">${data.DNS?'<button type="button" data-action="clear">移除凭据</button>':''}<button class="primary">保存</button></div></form>`
}

const download=(id,name)=>'/admin/api/download?id='+encodeURIComponent(id)+'&file='+name
const files=['cert.pem','fullchain.pem','chain.pem','privkey.pem']
function detail(c){
 return `<section class="panel"><div class="summary"><h2>${esc(c.Names[0])}</h2>${status(c)}</div>
 ${fields([['通用名 CN',esc(c.CN)||'—'],['备用名 SAN',esc(c.Names.join(', '))],['签发者',esc(c.Issuer)],['算法',esc(c.Algorithm)],['序列号',esc(c.Serial)],['有效期剩余',days(c)>0?days(c)+' 天':'已过期'],['生效时间',date(c.Start)],['到期时间',date(c.End)],['来源',c.Method==='import'?'外部导入 · 不自动续期':(c.Staging?'测试 · ':'生产 · ')+c.Method],['续期状态',esc(c.Result)+(c.Failures?' · 重试时间 '+date(c.Retry):'')],['部署路径',`<code>/data/certs/${c.ID}/current/</code>`],['网站绑定',cfg.Site.Certificate===c.ID?esc(cfg.Site.Domain):'未绑定']],'pad grid')}
 <div class="actions"><button data-action="delete" class="danger" ${cfg.Site.Certificate===c.ID?'disabled':''}>删除</button>
 <button data-action="renew" ${data.Busy||c.Method==='import'||Date.parse(c.Retry)>Date.now()?'disabled':''}>续期</button>
 <a class="btn primary" href="${download(c.ID,'bundle.zip')}">下载 ZIP</a></div></section>
 <section class="panel stack pad"><div class="tabs">${files.map(name=>`<button data-action="pem" data-file="${name}">${name}</button>`).join('')}</div>
 <div id="pem" class="stack"></div></section>`
}
async function pem(name,reveal=false){
 const id=location.hash.split('/')[1], box=$('#pem'), url=download(id,name)
 activePEM=name
 document.querySelectorAll('[data-file]').forEach(b=>b.classList.toggle('primary',b.dataset.file===name))
 if(name==='privkey.pem'&&!reveal){
  box.innerHTML=`<button data-action="show">显示私钥</button><a class="btn" href="${url}">下载私钥</a>`
  return
 }
 box.textContent='正在加载…'
 const content=await api(url.slice('/admin/api/'.length),undefined,true)
 if(activePEM!==name||!box.isConnected)return
 box.innerHTML=`<pre tabindex="0">${esc(content)}</pre><div class="row">
 ${name==='privkey.pem'?'<button data-action="hide">隐藏私钥</button>':''}
 <button data-action="copy">${icon('copy')}复制</button><a class="btn" href="${url}">下载</a></div>`
}
async function render(){
 if(location.pathname==='/admin/setup'){login();return}
 const [key,id]=location.hash.slice(1).split('/')
 const k=Object.hasOwn(pages,key)?key:'home'
 data=await api('status')
 cfg=data.Config
 certs=Object.values(cfg.Certs)
 let title=pages[k],actions='',html=''
 if(k==='certs'){
  if(id==='new'||id==='import'){
   title=id==='new'?'申请证书':'导入证书'
   html=order(id==='import')
  }else if(Object.hasOwn(cfg.Certs,id)){
   title='证书详情'
   html=detail(cfg.Certs[id])
  }else{
   actions=`<a class="btn" href="#certs/import">导入</a><a class="btn primary" href="#certs/new">${icon('plus')}申请证书</a>`
   html=`<section class="panel">${table()}</section>`
  }
  if(id)actions='<a href="#certs">返回证书列表</a>'
 }else{
  if(k==='home')actions=`<a class="btn" target="_blank" rel="noreferrer" href="/">访问网站 ${icon('arrow')}</a>`
  html=({home:overview,site,settings,dns,logs:()=>`<section class="panel">${logs()}</section>`})[k]()
 }
 document.title=title+' · Lite HTTP'
 $('#app').innerHTML=header(k)+`<main><div class="heading"><h1>${title}</h1><div class="row">${actions}</div></div>
 ${data.Busy?'<p class="notice">证书任务执行中，请稍后刷新。</p>':''}${html}</main>`
 if($('#pem'))await pem(files[0])
}
async function run(fn,btn){
 if(btn)btn.disabled=true
 try{await fn()}catch(e){
  if(e.message!=='请登录')toast(e.message,true)
  if(!$('#app header'))$('#app').innerHTML='<main><button data-action="retry">重新加载</button></main>'
 }finally{if(btn)btn.disabled=false}
}
document.addEventListener('submit',event=>{
 event.preventDefault()
 const f=event.target
 run(async()=>{
  const action=f.id
  let v=Object.fromEntries(new FormData(f))
  if(action==='login'||action==='setup'){
   location.assign((await api(action,v)).URL)
   return
  }
  if(action==='settings')v.Hours=Number(v.Hours)
  if(action==='order'){
   v.Names=v.Names.trim().toLowerCase().split(/[,，\s]+/)
   v.Staging=!!v.Staging
   v.Agree=!!v.Agree
   if(v.Method!=='import')toast('正在申请证书…')
  }
  if(action==='upload')v=v.File
  if(action==='restore'){
   if(!confirm('恢复备份中的网站与会话设置？'))return
   v=JSON.parse(await v.File.text())
  }
  await api(action,v)
  toast('操作成功')
  if(action==='order')location.hash='certs'
  else await render()
 },event.submitter)
})
document.addEventListener('click',event=>{
 const b=event.target.closest('[data-action]')
 if(!b)return
 const act=b.dataset.action
 run(async()=>{
  const id=location.hash.split('/')[1]
  switch(act){
  case 'theme':
   theme=localStorage.theme=({system:'dark',dark:'light',light:'system'})[theme]
   applyTheme()
   toast(({system:'跟随系统',dark:'深色',light:'浅色'})[theme])
   break
  case 'retry':await render();break
  case 'logout':await api('logout',{});location.replace('/admin/');break
  case 'pem':await pem(b.dataset.file);break
  case 'show':case 'hide':await pem('privkey.pem',act==='show');break
  case 'copy':case 'callback':
   await navigator.clipboard.writeText(act==='copy'?$('#pem pre').textContent:$('[name=Callback]').value)
   toast('已复制');break
  case 'delete':case 'renew':
   if(!confirm(act==='delete'?'永久删除此证书及其私钥？':'立即向 ACME 申请续期？'))return
   if(act==='renew')toast('正在续期…')
   await api(act+'?id='+encodeURIComponent(id),{})
   if(act==='delete')location.hash='certs'
   else await render()
   toast('操作成功')
   break
  case 'clear':
   if(confirm('移除后 DNS-01 将无法自动续期，继续？')){
    await api('dns',{Token:''});await render();toast('已移除')
   }
  }
 },b)
})
window.onhashchange=()=>{scrollTo(0,0);run(render)}
run(render)
