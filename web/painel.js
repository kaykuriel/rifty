const $=i=>document.getElementById(i), tela=$('tela'), g=tela.getContext('2d',{alpha:false});
const el=(t,c,x)=>{const e=document.createElement(t);if(c)e.className=c;if(x!=null)e.textContent=x;return e};
const svg=d=>{const s=document.createElementNS('http://www.w3.org/2000/svg','svg'),p=document.createElementNS('http://www.w3.org/2000/svg','path');s.setAttribute('viewBox','0 0 16 16');p.setAttribute('d',d);s.append(p);return s};
let ws, est={}, pcs=[], grupos=[], vendo=false, controla=false, erro='', alvo='';
document.documentElement.dataset.tema=localStorage.getItem('tema')||'escuro';
$('tema').onclick=()=>{const t=document.documentElement.dataset.tema==='claro'?'escuro':'claro';document.documentElement.dataset.tema=t;localStorage.setItem('tema',t)};
const manda=o=>ws&&ws.readyState===1&&ws.send(JSON.stringify(o));
const cmd=m=>manda({a:'cmd',m});

function ligar(){
  ws=new WebSocket(location.href.replace(/^http/,'ws').replace(/[^/]*$/,'')+'ws');
  ws.binaryType='arraybuffer';ws.onopen=()=>{$('sempre').disabled=false;chat.religou();chatLocal.religou()};
  ws.onmessage=e=>{
    if(e.data instanceof ArrayBuffer){fila=fila.then(()=>pintar(e.data)).catch(console.error);return}
    const m=JSON.parse(e.data);
    if(m.t==='estado'){est=m;mostrar()}
    else if(m.t==='pcs'){receberAgenda(m);if(vendo)mostrar();else listar()}
    else if(m.t==='encerrada'){est.saida=null;erro=m.motivo||'';mostrar();if(m.senha){erro='';mostrar();m.pc?pedirSenha(m.pc,m.motivo):pedirCodigo(ultimo,m.motivo)}}
    else if(m.t==='aviso'||m.t==='erro'){avisar(m.texto||'')}
    else if(m.t==='dica'){dica(m.texto)}
    else if(m.t==='cursor'){tela.style.cursor=controla&&ponteiros.test(m.c)?m.c:''}
    else if(m.t==='arq'){transf(m)}
    else if(m.t==='oferta'){oferta(m)}
    else if(m.t==='acessos'){acessos=m.l;historico()}
    else if(m.t==='abrirchat'){if(m.lado==='saida'){if(vendo&&typeof abrirChat==='function')abrirChat()}else abrirLocal()}
    else if(m.lado){chat.receber(m);chatLocal.receber(m)}
    else if(m.t==='mickey')mickeyEstado(m);
    else if(m.t==='atual')att(m);
    else if(m.t==='ajuste')ajuste(m);
  };
  ws.onclose=()=>{vendo=false;sinal('Painel desconectado. Tentando reconectar…',false);$('sempre').disabled=true;fecharMenu();$('visor').hidden=true;$('inicio').hidden=false;$('faixa').hidden=true;for(const d of document.querySelectorAll('dialog'))d.close();setTimeout(ligar,1500)};
}
function sinal(texto,ok){const s=$('sinal');s.className=ok?'':'ruim';s.lastChild.textContent=texto}
function avisar(t){$('nota').textContent=t;$('nota').hidden=!t}
let td;function dica(t){clearTimeout(td);avisar(t);td=setTimeout(()=>avisar(''),6000)}

function mostrar(){
  const s=est.saida, e=est.entrada, net=est.internet>0;
  $('codigo').textContent=$('meucod').textContent=est.codigo;
  $('tsempre').textContent=est.sempre?'O Rifty vai iniciar quando você entrar na sua conta.':'O Rifty só vai iniciar quando você o abrir.';
  $('sempre').checked=est.sempre;$('comsenha').checked=est.temSenha;$('mudar').hidden=$('gavisar').hidden=!est.temSenha;$('pc').textContent=est.nome;
  $('normal').checked=!est.semPedido;$('avisarsenha').checked=est.avisarSenha;
  const usando=e&&e.estado!=='pedido';
  sinal(usando?'Em acesso por '+e.nome:net||est.lan?'Pronto':est.brokers?'Conectando':'Sem conexão',net||est.lan);
  dados($('dados'),[['Nome',est.nome],['Sistema',est.sistema],['IP público',est.ipPub||'Não descoberto',1],['IP local',est.ipLoc||'Sem rede',1],['Rede local',est.lan?'Pronta':'Indisponível'],['Internet',net?'Pronta':est.brokers?'Sem acesso, tentando':'Desligada'],['Versão',est.versao],['Programa',est.programa,2]]);
  const ativo=!!(s&&s.fase==='ativo'&&!s.mickey),voltando=!ativo&&vendo&&!!s&&s.volta;
  mostrarMickey();
  if(voltando){congelada=true;controla=false;avisar('')}
  if(s)erro='';else avisar('');
  $('denovo').hidden=!!s||!erro||!refazer;
  $('fase').textContent=s?s.fase:erro;$('estado').hidden=!(s||erro);$('fase').className=s?'espera':'erro';$('cancelar').textContent=s?'Cancelar':'Fechar';
  $('inicio').hidden=ativo||voltando;$('visor').hidden=!ativo&&!voltando;$('voltando').hidden=!voltando;if(voltando)$('voltando').querySelector('p').textContent=s.fase;
  if(ativo){
    controla=s.controle;
    const p=pcs.find(p=>p.id===s.pc);
    $('quem').replaceChildren(...[p?p.nome:s.nome,s.comSenha?'Não supervisionado':'Normal',s.so,s.via&&s.via[0].toUpperCase()+s.via.slice(1),controla?'':'Só visualização'].filter(Boolean).map((t,i)=>el(i?'span':'b',t==='Só visualização'?'so':'',t)));
    $('cad').hidden=!controla;$('salvar').hidden=!!p;$('arquivos').hidden=!s.arq;$('conversar').hidden=!s.chat;
    const ms=s.telas||[],sel=$('monitor');sel.hidden=ms.length<2;
    if(sel.options.length!==ms.length)sel.replaceChildren(...ms.map((m,i)=>new Option(m.nome+' ('+m.w+'×'+m.h+')',i)));
    if(!vendo||congelada){if(!vendo)limparTela();vendo=true;congelada=false;reduzido=false;$('busca').value='';tela.style.cursor='';
      if(!s.volta){const o=est.painel||{};$('quali').value=o.quali||'auto';$('exibicao').value=o.exibicao||'ajustar';sel.value='0'} /* depois de uma queda, volta como estava */
      zoom=1;meioX=meioY=.5;requestAnimationFrame(encaixar);
      cmd({t:'monitor',n:+sel.value||0});qualidade();cmd({t:'refazer'});tela.focus()}
  }else if(!voltando){if(typeof chat!=='undefined'&&chat.aberto)chat.fechar();if($('bolha'))$('bolha').hidden=true;if(vendo){if(document.fullscreenElement)document.exitFullscreen();$('largar').hidden=$('recado').hidden=true;if($('dpc').open)$('dpc').close();rx=ry=0;dedos.clear();limparTela()}vendo=congelada=false}
  /* a janelinha do próprio Rifty já mostra o pedido e o aviso; o painel só repete se ela não puder aparecer */
  const f=$('faixa');f.hidden=!(usando&&e.avisa&&est.semTela);
  $('agora').hidden=!usando;
  if(usando){$('agora').querySelector('b').textContent=e.nome+(e.estado==='ativo'?(e.controle?' está vendo e controlando':' está vendo a tela'):' está se conectando');$('agora').querySelector('small').textContent=(e.senha?'Acesso não supervisionado':'Acesso normal')+(e.so?', '+e.so:'');$('falar').hidden=!e.chatVisivel}
  if(e)f.querySelector('span').textContent=e.nome+(e.estado==='ativo'?(e.controle?' está vendo e controlando este computador':' está vendo esta tela'):' está se conectando…');
  const p=$('pedido');
  if(e&&e.estado==='pedido'&&est.semTela){$('ptit').textContent=e.nome+' ('+e.so+') quer acessar este computador';if(!p.open)p.showModal();document.title='● Pedido de acesso'}
  else{if(p.open)p.close();titulo()}
  bolhaLocal();if(typeof bolhaChat==='function')bolhaChat();
  listar();
}
let congelada=false,novasDele=0;
function titulo(){document.title=(novasDele&&vendo?'('+novasDele+') ':'')+(vendo&&$('quem').firstChild?$('quem').firstChild.textContent+' no Rifty':'Rifty')}
function dados(d,l){d.replaceChildren(...l.filter(x=>x[1]).flatMap(([a,b,m])=>[el('dt','',a),el('dd',m===2?'mono quebra':m?'mono':'',b)]))}

/* ---- computadores salvos ---- */
function quando(t){
  if(!t)return '';
  const d=new Date(t),s=(Date.now()-t)/1000,h=d.toLocaleTimeString('pt-BR',{hour:'2-digit',minute:'2-digit'});
  if(s<60)return 'agora';if(s<3600)return 'há '+Math.floor(s/60)+' min';
  const dia=x=>new Date(x).setHours(0,0,0,0),n=Math.round((dia(Date.now())-dia(t))/864e5);
  return n===0?'hoje, '+h:n===1?'ontem, '+h:d.toLocaleDateString('pt-BR',{day:'2-digit',month:'2-digit',year:n>300?'numeric':undefined})+', '+h;
}
const estado=p=>p.estado==='on'?['Online',p.info.sem_pedido?'Só com senha':p.info.senha?'Normal ou com senha':'Só acesso normal']:p.estado==='uso'?['Em uso','Alguém está acessando']:p.estado==='off'?['Offline',p.visto?'Visto '+quando(p.visto):'Nunca visto ligado']:['Verificando…',''];
const E={olho:'M1.500 8S3.800 3.500 8 3.500 14.500 8 14.500 8 12.200 12.500 8 12.500 1.500 8 1.500 8z',seta:'M4 6l4 4 4-4',pontos:'M3 8h.01M8 8h.01M13 8h.01',estrela:'M8 2l1.800 3.900 4.200.5-3.100 2.900.8 4.200L8 11.400 4.300 13.500l.8-4.200L2 6.400l4.200-.5z',mon:'M2 3h12v8H2zM6 13.500h4M8 11v2.500',ligar:'M3 8h9.500M9 4.500L12.500 8 9 11.500'};
const semAcento=t=>(t||'').normalize('NFD').replace(/[\u0300-\u036f]/g,'').toLowerCase();
let assinaturaAgenda = '', gruposPorId = new Map(), indiceBusca = new Map();
const grupoDe = p => gruposPorId.get(p.grupo);
function receberAgenda(m) {
  const lista = m.l || [], novosGrupos = m.g || [];
  const assinatura = JSON.stringify([lista, novosGrupos]);
  if (assinatura === assinaturaAgenda) return;
  pcs = lista;
  grupos = novosGrupos;
  gruposPorId = new Map(grupos.map(g => [g.id, g]));
  indiceBusca = new Map(pcs.map(p => {
    const info = p.info || {};
    const situacao = {on:'online', off:'offline', uso:'em uso'}[p.estado] || '';
    const texto = [p.nome, grupoDe(p)?.nome, info.nome, info.so, info.ip_pub, info.ip_loc,
      p.obs, p.codigo, p.codigo.replace(/-/g,''), situacao].join('\n');
    return [p.id, semAcento(texto)];
  }));
  assinaturaAgenda = assinatura;
  antes = '';
}
/* um código tem 12 letras e números, sem 0, 1, I e O */
const comoCodigo=t=>{const c=t.toUpperCase().replace(/[\s-]/g,'');return /^[A-HJ-NP-Z2-9]{1,12}$/.test(c)?c:''};
const espaca=c=>c.replace(/(.{4})(?=.)/g,'$1 ');
let filtro='todos',aberto='',cursor='',antes='',arrasta=null,visiveis=[],ultimo='';
const filtros={todos:()=>true,on:p=>p.estado==='on'||p.estado==='uso',fixo:p=>p.fixo,off:p=>p.estado==='off'};
const passa=p=>filtro in filtros?filtros[filtro](p):p.grupo===filtro;

/* realça o trecho achado sem perder os acentos do original */
function realce(e,texto,termos){
  const s=semAcento(texto),l=[...texto];
  if(!termos.length||s.length!==l.length){e.append(texto);return e}
  const m=new Array(l.length).fill(false);
  for(const t of termos)for(let i=s.indexOf(t);i>=0;i=s.indexOf(t,i+1))m.fill(true,i,i+t.length);
  for(let i=0;i<l.length;){let j=i;while(j<l.length&&m[j]===m[i])j++;const x=l.slice(i,j).join('');e.append(m[i]?el('mark','',x):x);i=j}
  return e;
}
/* redesenhar entre o apertar e o soltar do mouse faria o clique cair no vazio: espera soltar */
let apertado=0,depois=0;
const largou=()=>{apertado=0;if(arrasta){arrasta=null;antes=''}}; /* se o navegador não avisar que o arrasto acabou, o próximo movimento avisa */
addEventListener('pointerdown',()=>{largou();apertado=performance.now()},true);
addEventListener('pointermove',e=>{if(!e.buttons)largou()},true);
for(const t of ['pointerup','pointercancel'])addEventListener(t,()=>apertado=0,true);
function listar(){
  clearTimeout(depois);
  if ($('inicio').hidden) return;
  if(arrasta||(apertado&&performance.now()-apertado<1500)){depois=setTimeout(listar,120);return}
  const q=$('busca').value.trim(), termos=semAcento(q).split(/\s+/).filter(Boolean), v=est.saida, cod=comoCodigo(q);
  $('busca').classList.toggle('cod',cod.length>=5&&/\d/.test(cod)||cod.length===12);
  if(!(filtro in filtros)&&!grupos.some(g=>g.id===filtro))filtro='todos';
  const chave = JSON.stringify([v && [v.pc,v.fase],q,filtro,aberto,Math.floor(Date.now()/6e4)]);
  if (chave === antes) return;
  antes = chave;
  let l = pcs.filter(p => passa(p) && termos.every(t => indiceBusca.get(p.id).includes(t)));
  const igual = cod.length === 12 ? pcs.find(p => p.codigo.replace(/-/g,'') === cod) : null;
  if (igual) l = [igual];
  const foco=document.activeElement&&document.activeElement.dataset.k;

  /* filtros */
  const n=f=>pcs.filter(f).length, bf=(id,nome,q)=>{const b=el('button','',nome);b.append(el('i','',q));b.setAttribute('aria-pressed',filtro===id);b.dataset.k='f'+id;b.onclick=()=>{filtro=filtro===id?'todos':id;listar()};if(!(id in filtros))receber(b,id);return b};
  $('filtros').hidden=!pcs.length;
  $('filtros').replaceChildren(bf('todos','Todos',pcs.length),bf('on','Online',n(filtros.on)),bf('off','Offline',n(filtros.off)),...(n(filtros.fixo)?[bf('fixo','Favoritos',n(filtros.fixo))]:[]),...grupos.map(g=>bf(g.id,g.nome,n(p=>p.grupo===g.id))));

  const d=[];visiveis=[];
  if(cod.length===12&&!igual){
    const r=linhaCodigo(cod);d.push(r);visiveis.push({id:'cod',fazer:()=>pedirCodigo(cod)});
  }
  const linhas=ps=>ps.map(p=>{visiveis.push({id:p.id,p,fazer:()=>acessar(p)});return linha(p,termos,v)});
  if(!pcs.length&&!grupos.length){
    if(!d.length){const x=el('div','vazio'),b=el('button','','Adicionar computador');b.onclick=()=>editar();x.style.borderTop='1px solid var(--linha)';
      x.append(el('h2','',q?'Continue o código':'Nenhum computador salvo'),el('p','',q?(cod?'Faltam '+(12-cod.length)+' caracteres.':'O código tem 12 letras e números, sem 0, 1, I e O.'):'Cole um código ali em cima para acessar agora, ou salve os que você usa sempre para achar pelo nome.'));if(!q)x.append(b);d.push(x)}
  }else if(!l.length&&(q||filtro!=='todos')){
    if(!d.length){const x=el('div','vazio');x.style.borderTop='1px solid var(--linha)';const g=grupos.find(g=>g.id===filtro);
      x.append(el('h2','',q?'Nada encontrado':g?g.nome+' está vazio':'Nenhum por aqui'),el('p','',q?(cod.length>=5?'Se for um código, faltam '+(12-cod.length)+' caracteres.':'Nenhum computador combina com "'+q+'"'+(filtro==='todos'?'.':' neste filtro.')):g?'Arraste computadores para cá ou adicione um novo.':'Nenhum computador combina com este filtro.'));
      if(q&&filtro!=='todos'){const b=el('button','','Buscar em todos');b.onclick=()=>{filtro='todos';listar();$('busca').focus()};x.append(b)}
      else if(!q&&g){const b=el('button','','Adicionar em '+g.nome);b.onclick=()=>editar(null,false,g.id);x.append(b)}
      d.push(x)}
  }else{
    const secoes=[...grupos.map(g=>[g,l.filter(p=>p.grupo===g.id)]),[null,l.filter(p=>!grupoDe(p))]];
    for(const [g,ps] of secoes){
      if(!ps.length&&(!g||q||filtro!=='todos'))continue;
      const fechado=g&&g.fechado&&!q&&filtro==='todos';
      if(grupos.length){const c=cabeca(g,ps,fechado);d.push(c)}
      if(!fechado){const o=[...ps].sort((a,b)=>(b.fixo?1:0)-(a.fixo?1:0));d.push(...linhas(o))}
    }
  }
  if(!visiveis.some(x=>x.id===cursor))cursor=q&&visiveis.length?visiveis[0].id:'';
  $('lista').replaceChildren(...d);marcar();
  $('dica').textContent=q?'Enter acessa':'Ctrl K';
  if(foco){const f=document.querySelector('[data-k="'+foco+'"]');if(f)f.focus()}
}
function marcar(rolar){
  for(const e of document.querySelectorAll('#lista .aqui'))e.classList.remove('aqui');
  const e=cursor&&$('pc-'+cursor);$('busca').setAttribute('aria-activedescendant',e?e.id:'');
  if(e){e.classList.add('aqui');if(rolar)e.scrollIntoView({block:'nearest'})}
}
function linhaCodigo(cod){
  const c=el('div','pc on'),r=el('div','pcl'),t=el('div','tela'),n=el('div'),a=el('div','acoes'),b=el('button','baixo forte','Conectar');
  c.id='pc-cod';r.style.gridTemplateColumns='40px minmax(0,1fr) auto';t.append(svg(E.ligar));n.append(el('b','mono','Conectar a '+espaca(cod)),el('small','','Este código ainda não está salvo'));b.disabled=!!est.saida;
  r.onclick=()=>pedirCodigo(cod);a.append(b);r.append(t,n,a);c.append(r);return c;
}
function cabeca(g,ps,fechado){
  const h=el('div','gr'+(fechado?' fechado':'')),b=el('button','abre'),on=ps.filter(filtros.on).length;
  b.append(...(g?[svg(E.seta)]:[]),el('span','',g?g.nome:'Sem grupo'));
  h.append(b,el('small','',ps.length?on+' de '+ps.length+' online':'Vazio. Arraste computadores para cá.'));
  if(g){b.setAttribute('aria-expanded',!fechado);b.dataset.k='g'+g.id;b.onclick=()=>manda({a:'grupoFechar',id:g.id,v:!g.fechado});
    const m=el('button','baixo leve so');m.append(svg(E.pontos));m.firstChild.style.strokeWidth=2.4;m.setAttribute('aria-label','Opções do grupo '+g.nome);m.dataset.k='m'+g.id;
    m.onclick=()=>{const i=grupos.findIndex(x=>x.id===g.id);menu(m,[['Adicionar computador aqui',()=>editar(null,false,g.id)],['Renomear',()=>editarGrupo(g)],...(i>0?[['Mover para cima',()=>manda({a:'grupoMover',id:g.id,v:true})]]:[]),...(i<grupos.length-1?[['Mover para baixo',()=>manda({a:'grupoMover',id:g.id})]]:[]),0,['Excluir grupo',()=>certeza('Excluir o grupo '+g.nome+'?','Os computadores dele não são apagados, só ficam sem grupo.','Excluir grupo',()=>manda({a:'grupoRemover',id:g.id}))]])};h.append(m)}
  else b.style.cursor='default';
  receber(h,g?g.id:'');return h;
}
function linha(p,termos,v){
  const c=el('div','pc '+(p.estado||'')),r=el('div','pcl'),t=el('div','tela'),n=el('div'),ip=el('div','c3'),s=el('div','c4'),u=el('div','c5'),a=el('div','acoes');
  c.id='pc-'+p.id;c.draggable=true;
  c.ondragstart=e=>{arrasta=p;e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('text/plain',p.nome)};c.ondragend=()=>{arrasta=null;antes='';listar()};
  t.append(svg(E.mon),el('i'));
  const [e1,e2]=estado(p),nome=realce(el('b'),p.nome,termos);if(p.fixo)nome.append(svg(E.estrela));
  const sub=[p.info.nome,p.info.so].filter(Boolean).join(', ')||p.codigo,o=p.obs.split('\n').find(x=>termos.length&&termos.some(t=>semAcento(x).includes(t)));
  n.append(nome,realce(el('small'),o||sub,termos));
  ip.append(realce(el('b','mono'),p.info.ip_pub||'Sem IP',termos),el('small','','IP público'));
  s.append(el('b','',e1),el('small','',e2));
  u.append(el('b','',p.acesso?quando(p.acesso):'Nunca'),el('small','','Último acesso'));
  const indo=v&&v.pc===p.id&&v.fase!=='ativo',b=el('button','baixo'+(p.estado==='on'?' forte':''),indo?'Abrindo…':'Acessar');b.disabled=!!v;b.dataset.k='a'+p.id;b.onclick=e=>{e.stopPropagation();acessar(p)};
  const m=el('button','baixo leve so');m.setAttribute('aria-label','Opções de '+p.nome);m.dataset.k='e'+p.id;m.append(svg(E.pontos));m.firstChild.style.strokeWidth=2.4;m.onclick=e=>{e.stopPropagation();menuPC(m,p)};
  r.onclick=()=>{aberto=aberto===p.id?'':p.id;cursor=p.id;listar()};r.oncontextmenu=e=>{e.preventDefault();menuPC(e,p)};
  a.append(b,m);r.append(t,n,ip,s,u,a);c.append(r);if(aberto===p.id)c.append(detalhes(p));return c;
}
function detalhes(p){
  const d=el('dl','mais'),i=p.info,g=grupoDe(p);
  for(const [k,x,copia] of [['Nome na rede',i.nome,1],['Sistema',i.so],['IP público',i.ip_pub,2],['IP local',i.ip_loc,2],['Código',p.codigo,2],['Grupo',g?g.nome:'Sem grupo'],['Senha',p.guardada?'Guardada':'Pedida a cada acesso'],['Rifty',i.versao&&'Versão '+i.versao],['Visto por último',p.visto?quando(p.visto):'Nunca'],['Último acesso',p.acesso?quando(p.acesso):'Nunca']]){
    if(!x)continue;const e=el('div'),v=el('dd');
    if(copia){const b=el('button','copia'+(copia===2?' mono':''),x);b.title='Copiar';b.onclick=async()=>{try{await navigator.clipboard.writeText(x);b.textContent='Copiado';setTimeout(()=>b.textContent=x,1200)}catch{}};v.append(b)}else v.textContent=x;
    e.append(el('dt','',k),v);d.append(e);
  }
  const e=el('div','larga'),v=el('dd','',p.obs),b=el('button','texto',p.obs?'Editar':'Escrever observações');b.onclick=()=>{editar(p);$('obspc').focus()};
  e.append(el('dt','','Observações'),v);v.append(p.obs?'\n':'',b);d.append(e);return d;
}
/* soltar um computador em cima de um grupo muda ele de grupo */
function receber(e,id){
  e.ondragover=x=>{if(arrasta){x.preventDefault();x.dataTransfer.dropEffect='move';e.classList.add('alvo')}};
  e.ondragleave=()=>e.classList.remove('alvo');
  e.ondrop=x=>{if(!arrasta)return;x.preventDefault();x.stopPropagation();e.classList.remove('alvo');const p=arrasta;arrasta=null;if((p.grupo||'')!==id)manda({a:'pcMover',id:p.id,grupo:id})};
}
setInterval(()=>{if(!vendo)listar()},2e4);

/* ---- menus e confirmações ---- */
let donoMenu=null,rolagem=0;
function menu(onde,itens){
  const m=$('menu');if(!m.hidden&&donoMenu===onde){fecharMenu();return}
  donoMenu=onde;rolagem=scrollY;
  m.replaceChildren(...itens.map(x=>{if(!x)return el('hr');if(typeof x==='string')return el('p','',x);const b=el('button','',x[0]);b.setAttribute('role',x[2]===undefined?'menuitem':'menuitemradio');if(x[2]!==undefined)b.setAttribute('aria-checked',x[2]);b.onclick=()=>{fecharMenu();x[1]()};return b}));
  m.hidden=false;
  const r=onde.getBoundingClientRect?onde.getBoundingClientRect():{left:onde.clientX,right:onde.clientX+m.offsetWidth,top:onde.clientY,bottom:onde.clientY},w=m.offsetWidth,h=m.offsetHeight;
  m.style.left=Math.max(8,Math.min(innerWidth-w-8,r.right-w))+'px';m.style.top=(r.bottom+h+8>innerHeight?Math.max(8,r.top-h-4):r.bottom+4)+'px';
  m.querySelector('button').focus();
}
function fecharMenu(volta){const m=$('menu');if(m.hidden)return;m.hidden=true;if(volta&&donoMenu&&donoMenu.focus){const k=donoMenu.dataset.k,e=k&&document.querySelector('[data-k="'+k+'"]');if(e)e.focus()}donoMenu=null}
addEventListener('pointerdown',e=>{if(!$('menu').contains(e.target)&&!(donoMenu&&donoMenu.contains&&donoMenu.contains(e.target)))fecharMenu()});
addEventListener('scroll',()=>{if(Math.abs(scrollY-rolagem)>8)fecharMenu()},{passive:true});addEventListener('resize',()=>fecharMenu());
$('menu').onkeydown=e=>{const l=[...$('menu').querySelectorAll('button')],i=l.indexOf(document.activeElement);
  if(e.key==='ArrowDown'||e.key==='ArrowUp'){e.preventDefault();l[(i+(e.key==='ArrowDown'?1:-1)+l.length)%l.length].focus()}
  else if(e.key==='Escape'||e.key==='Tab'){e.preventDefault();e.stopPropagation();fecharMenu(true)}};
function menuPC(onde,p){
  const g=p.grupo&&grupoDe(p)?p.grupo:'';
  menu(onde,[...(est.saida?[]:[['Acessar',()=>acessar(p)],...(p.guardada&&!p.info.sem_pedido?[['Acesso normal (pedir para aceitar)',()=>pedirAcesso({a:'pcAcessar',id:p.id,v:true})]]:[])]),[aberto===p.id?'Esconder detalhes':'Ver detalhes',()=>{aberto=aberto===p.id?'':p.id;listar()}],['Editar',()=>editar(p)],[p.fixo?'Tirar dos favoritos':'Pôr nos favoritos',()=>manda({a:'pcFixar',id:p.id,v:!p.fixo})],
    ...(grupos.length?[0,'Mover para',...grupos.map(x=>[x.nome,()=>manda({a:'pcMover',id:p.id,grupo:x.id}),x.id===g]),['Sem grupo',()=>manda({a:'pcMover',id:p.id,grupo:''}),!g]]:[]),
    0,['Remover',()=>certeza('Remover '+p.nome+' da lista?','Some só daqui. O Rifty continua instalado naquele computador, e dá para adicionar de novo com o código dele.','Remover',()=>manda({a:'pcRemover',id:p.id}))]]);
}
let sim=null;
function certeza(titulo,texto,botao,f){$('tcerteza').textContent=titulo;$('mcerteza').textContent=texto;$('bcerteza').textContent=botao;sim=f;$('dcerteza').showModal();$('dcerteza').querySelector('.fechar').focus()}
$('fcerteza').onsubmit=e=>{e.preventDefault();$('dcerteza').close();if(sim)sim();sim=null};
let grupoAlvo='';
function editarGrupo(g){grupoAlvo=g?g.id:'';$('tgrupo').textContent=g?'Renomear grupo':'Novo grupo';$('nomeg').value=g?g.nome:'';$('egrupo').textContent='';$('dgrupo').showModal();$('nomeg').focus();$('nomeg').select()}
$('fgrupo').onsubmit=e=>{e.preventDefault();manda({a:'grupoSalvar',id:grupoAlvo,nome:$('nomeg').value})};
$('addg').onclick=()=>editarGrupo();

/* ---- levar a lista para outro computador ---- */
$('mais').append(svg(E.pontos));$('mais').firstChild.style.strokeWidth=2.4;
$('mais').onclick=()=>menu($('mais'),[...(pcs.length||grupos.length?[['Exportar lista',exportar]]:[]),['Importar lista',()=>$('lerlista').click()]]);
function exportar(){
  certeza('Exportar a lista?','O arquivo leva nomes, códigos, grupos e observações, sem as senhas. Quem tiver o arquivo consegue pedir acesso a esses computadores, então guarde bem.','Exportar',()=>{
    const nome=p=>{const g=grupoDe(p);return g?g.nome:''},a=el('a');
    a.href=URL.createObjectURL(new Blob([JSON.stringify({rifty:1,grupos:grupos.map(g=>g.nome),computadores:pcs.map(p=>({nome:p.nome,codigo:p.codigo,grupo:nome(p),obs:p.obs,fixo:p.fixo}))},null,2)],{type:'application/json'}));
    a.download='rifty-computadores.json';a.click();setTimeout(()=>URL.revokeObjectURL(a.href),1e4)});
}
let tempoResumo;
$('lerlista').onchange=async e=>{
  const f=e.target.files[0];e.target.value='';if(!f)return;
  let m;try{m=await(await fetch('importar',{method:'POST',body:f})).json()}catch{m={erro:'não consegui ler o arquivo'}}
  const n=(x,um,mais)=>x===1?'1 '+um:x+' '+mais;
  const partes = [];
  if (m.novos) partes.push(n(m.novos,'computador adicionado','computadores adicionados'));
  if (m.grupos) partes.push(n(m.grupos,'grupo adicionado','grupos adicionados'));
  if (m.iguais) partes.push(n(m.iguais,'já estava na lista','já estavam na lista'));
  $('resumo').textContent = m.erro ? 'Falha ao importar: ' + m.erro : (partes.join(', ') || 'Nada novo') + '.';
  $('resumo').hidden=false; clearTimeout(tempoResumo);
  tempoResumo=setTimeout(()=>$('resumo').hidden=true,8000);
};

/* ---- acessar: normal (alguém aceita) ou não supervisionado (com senha) ---- */
let refazer=null,ultimoTipo='normal';
const pedirAcesso=m=>{erro='';refazer=()=>pedirAcesso(m);manda(m)};
function acessar(p){
  if(est.saida)return;
  if(p.guardada)pedirAcesso({a:'pcAcessar',id:p.id});
  else if((p.estado==='on'||p.estado==='uso')&&!p.info.senha&&!p.info.sem_pedido)pedirAcesso({a:'pcAcessar',id:p.id,v:true}); /* só há um jeito: não pergunta */
  else pedirSenha(p.id);
}
function abrirAcesso(titulo,aviso,p){
  const sabe=p&&(p.estado==='on'||p.estado==='uso'); /* só dá para confiar no que ele contou agora */
  const semSenha=sabe&&!p.info.senha,semNormal=!!(p&&p.info.sem_pedido);
  $('tacesso').textContent=titulo;$('macesso').textContent=aviso||'';$('senhapc').value='';
  $('tsenha').disabled=semSenha;$('tnormal').disabled=semNormal;
  $('tsenha').parentNode.querySelector('small').textContent=semSenha?'Esse computador não tem senha. Dá para criar uma no painel dele.':'Você entra com a senha dele, sem ninguém aceitar.';
  $('tnormal').parentNode.querySelector('small').textContent=semNormal?'Esse computador não aceita pedidos, só a senha.':'Alguém aceita no outro computador, vê que você está lá e pode encerrar.';
  const senha=!semSenha&&(semNormal||!!aviso||(p?p.info.senha:ultimoTipo==='senha'));
  $(senha?'tsenha':'tnormal').checked=true;$('gsenha').dataset.salvo=p?1:'';
  if(!$('dacesso').open)$('dacesso').showModal();trocarTipo();
}
function trocarTipo(){
  const s=$('tsenha').checked;$('csenha').hidden=!s;$('gsenha').hidden=!s||!$('gsenha').dataset.salvo;$('senhapc').required=s;
  $('entrar').textContent=s?'Entrar':'Pedir acesso';(s?$('senhapc'):$('tnormal')).focus();
}
$('tnormal').onchange=$('tsenha').onchange=trocarTipo;
function pedirSenha(id,aviso){const p=pcs.find(p=>p.id===id);if(p){alvo=id;ultimo='';abrirAcesso('Acessar '+p.nome,aviso,p)}}
function pedirCodigo(cod,aviso){if(cod&&!est.saida){alvo='';ultimo=cod;abrirAcesso('Acessar '+espaca(cod),aviso)}}
$('facesso').onsubmit=e=>{
  e.preventDefault();const s=$('tsenha').checked,senha=s?$('senhapc').value:'';if(s&&!senha)return $('senhapc').focus();
  ultimoTipo=s?'senha':'normal';
  if(alvo)pedirAcesso({a:'pcAcessar',id:alvo,senha,guardar:s&&$('guardasenha').checked,v:!s});
  else pedirAcesso({a:'conectar',codigo:ultimo,senha});
  $('senhapc').value='';$('dacesso').close();
};
$('denovo').onclick=()=>{if(refazer&&!est.saida)refazer()};

/* ---- quem acessou este computador ---- */
let acessos=[];
const duracao=ms=>{const m=Math.round(ms/6e4);return m<1?'menos de 1 min':m<60?m+' min':Math.floor(m/60)+' h '+(m%60?m%60+' min':'')};
function historico(){
  $('acessos').replaceChildren(...acessos.slice(0,12).map((a,i)=>{
    const l=el('div','ac');l.append(el('b','',a.nome+(a.so?' ('+a.so+')':'')),el('span','',(a.senha?'Não supervisionado':'Normal')+(a.controle?'':', só vendo')),el('span','',quando(a.ini)),el('span','',a.fim?duracao(a.fim-a.ini):!i&&est.entrada?'Agora':''));return l}));
}
let novasLocal=0;
const chatLocal=criarChat($('chatlocal'),{lado:'entrada',manda,aoFechar:()=>bolhaLocal(),aoMudar:e=>{novasLocal=e.novas;$('falar').textContent=e.novas?'Chat ('+e.novas+')':'Chat';bolhaLocal()},aoChegar:()=>{}});
$('falar').onclick=()=>chatLocal.aberto?chatLocal.fechar():abrirLocal();
function abrirLocal(){chatLocal.abrir();bolhaLocal()}
/* bolinha flutuante do lado de quem é acessado: aparece se a conversa começou e foi fechada */
function bolhaLocal(){
  // A bolinha nativa (na ilha) cuida disso; esta na página é só reserva (est.semTela).
  const e=est.entrada,mostra=est.semTela&&!!e&&e.chatVisivel&&chatLocal.comecou&&!chatLocal.aberto&&!vendo;
  $('bolhalocal').hidden=!mostra;
  const i=$('bolhalocal').querySelector('i');i.textContent=novasLocal>9?'9+':novasLocal;i.hidden=!novasLocal;
}
$('bolhalocal').onclick=abrirLocal;
$('tirar').onclick=()=>manda({a:'expulsar'});

/* ---- adicionar e editar ---- */
let esquecer=false,daSessao=false;
function editar(p,sessao,g){
  alvo=p?p.id:'';esquecer=false;daSessao=!!sessao;$('epc').textContent='';
  $('tpc').textContent=p?'Editar '+p.nome:sessao?'Salvar este computador':'Adicionar computador';
  const c=comoCodigo($('busca').value);
  $('nomepc').value=p?p.nome:sessao?est.saida.nome:'';$('codpc').value=p?p.codigo:!sessao&&c.length===12?espaca(c):'';$('obspc').value=p?p.obs:'';
  $('grupopc').replaceChildren(new Option('Sem grupo',''),...grupos.map(g=>new Option(g.nome,g.id)),new Option('Criar um grupo novo…','+'));
  $('grupopc').value=p&&grupoDe(p)?p.grupo:g||(!p&&grupos.some(g=>g.id===filtro)?filtro:'');$('novogpc').value='';$('ngpc').hidden=true;
  $('cpc').hidden=daSessao;$('gpc').hidden=!(sessao&&est.saida.comSenha);
  const s=$('spc');s.hidden=daSessao;s.replaceChildren(p&&p.guardada?'A senha está guardada. ':p?'A senha é pedida a cada acesso.':'A senha é pedida no primeiro acesso e pode ficar guardada.');
  if(p&&p.guardada){const b=el('button','texto','Esquecer senha');b.type='button';b.onclick=()=>{esquecer=true;s.textContent='A senha será esquecida quando você salvar.'};s.append(b)}
  $('dpc').showModal();$('nomepc').focus();$('nomepc').select();
}
$('grupopc').onchange=()=>{const n=$('grupopc').value==='+';$('ngpc').hidden=!n;if(n)$('novogpc').focus()};
$('fpc').onsubmit=e=>{e.preventDefault();const n=$('grupopc').value==='+';
  if(n&&!$('novogpc').value.trim()){$('epc').textContent='Dê um nome para o grupo novo.';$('novogpc').focus();return}
  manda({a:'pcSalvar',id:alvo,nome:$('nomepc').value,codigo:daSessao?'':$('codpc').value||'-',grupo:n?'':$('grupopc').value,grupoNovo:n?$('novogpc').value:'',obs:$('obspc').value,guardar:$('guardapc').checked,esquecer})};
$('add').onclick=()=>editar();$('salvar').onclick=()=>editar(null,true);
$('dpc').onclose=()=>{if(vendo)tela.focus()};

/* ---- busca pelo teclado ---- */
$('busca').oninput = () => {
  const campo = $('busca'), codigo = comoCodigo(campo.value);
  if (codigo.length === 12) campo.value = espaca(codigo);
  cursor = '';
  antes = '';
  if (erro && !est.saida) {
    erro = '';
    mostrar();
  } else {
    listar();
  }
};
$('busca').onkeydown=e=>{
  const i=visiveis.findIndex(x=>x.id===cursor);
  if(e.key==='ArrowDown'||e.key==='ArrowUp'){e.preventDefault();if(!visiveis.length)return;const j=i<0?(e.key==='ArrowDown'?0:visiveis.length-1):Math.max(0,Math.min(visiveis.length-1,i+(e.key==='ArrowDown'?1:-1)));cursor=visiveis[j].id;marcar(true)}
  else if(e.key==='Enter'){e.preventDefault();if(i>=0&&!est.saida)visiveis[i].fazer()}
  else if(e.key==='Escape'){if($('busca').value){e.preventDefault();$('busca').value='';cursor='';listar()}else{aberto='';listar()}}
};
addEventListener('keydown',e=>{
  if(vendo||document.querySelector('dialog[open]'))return;
  const campo=/^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement.tagName);
  if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='k'||e.key==='/'&&!campo){e.preventDefault();$('aba1').click();$('busca').focus();$('busca').select()}
});
addEventListener('paste',e=>{ /* colar um código em qualquer lugar da tela já busca por ele */
  if(vendo||document.querySelector('dialog[open]')||/^(INPUT|TEXTAREA)$/.test(document.activeElement.tagName))return;
  const c=comoCodigo((e.clipboardData.getData('text')||'').trim());if(c.length===12){e.preventDefault();$('aba1').click();$('busca').value=espaca(c);$('busca').focus();listar()}
});

/* ---- campos e botões ---- */
$('sair').onclick=()=>manda({a:'desconectar'});
// enquanto digita: maiúsculas e traços a cada 4, só caracteres válidos
// --- Mouse e teclado: conectar e arrastar a caixa pra encostar no seu PC ---
let mkFase='', mkViz=null, mkStaged='';
const EUW=156,EUH=94,GAP=8;
function mkPosEu(){
  const cv=$('mk-canvas'),eu=$('mk-eu');if(!cv.clientWidth)return;
  eu.style.left=Math.round((cv.clientWidth-EUW)/2)+'px';
  eu.style.top=Math.round((cv.clientHeight-EUH)/2)+'px';
}
function mkColoca(box,lado){
  const eu=$('mk-eu'),l=eu.offsetLeft,t=eu.offsetTop;
  if(lado==='e'){box.style.left=(l-EUW-GAP)+'px';box.style.top=t+'px'}
  else if(lado==='c'){box.style.top=(t-EUH-GAP)+'px';box.style.left=l+'px'}
  else if(lado==='b'){box.style.top=(t+EUH+GAP)+'px';box.style.left=l+'px'}
  else{box.style.left=(l+EUW+GAP)+'px';box.style.top=t+'px'} // 'd' (padrão): à direita
}
function mkLadoPerto(box){
  const eu=$('mk-eu'),dx=(box.offsetLeft)-(eu.offsetLeft),dy=(box.offsetTop)-(eu.offsetTop);
  return Math.abs(dx)>=Math.abs(dy)?(dx>0?'d':'e'):(dy>0?'b':'c');
}
function mkMostraSalvar(){$('mk-salvar').hidden=!(mkStaged&&est.saida&&mkStaged!==est.saida.borda)}
function mkCriaViz(nome,online){
  const b=el('div','mk-box mk-viz');
  b.append(el('i','pt'+(online?'':' off')),document.createTextNode(nome||'O outro computador'));
  b.onpointerdown=e=>{
    e.preventDefault();b.setPointerCapture(e.pointerId);b.classList.add('pegando');
    const cv=$('mk-canvas'),ox=e.clientX-b.offsetLeft,oy=e.clientY-b.offsetTop;
    b.onpointermove=ev=>{
      let x=Math.max(0,Math.min(cv.clientWidth-EUW,ev.clientX-ox));
      let y=Math.max(0,Math.min(cv.clientHeight-EUH,ev.clientY-oy));
      b.style.left=x+'px';b.style.top=y+'px';
    };
    b.onpointerup=()=>{
      b.classList.remove('pegando');b.onpointermove=null;b.onpointerup=null;
      const lado=mkLadoPerto(b);mkColoca(b,lado);mkStaged=lado;mkMostraSalvar(); // só pré-visualiza; Salvar confirma
    };
  };
  return b;
}
$('mk-salvarbtn').onclick=()=>{if(mkStaged){manda({a:'mkborda',borda:mkStaged});mkStaged='';$('mk-salvar').hidden=true}};
$('mk-desfazer').onclick=()=>{mkStaged='';if(mkViz&&est.saida)mkColoca(mkViz,est.saida.borda||'d');$('mk-salvar').hidden=true};
$('mk-codigo').oninput=e=>{const c=e.target.value.toUpperCase().replace(/[^A-HJ-NP-Z2-9]/g,'').slice(0,12);e.target.value=c.replace(/(.{4})(?=.)/g,'$1-')};
function mkConectar(cod){
  if(!cod){$('mk-erro').className='nota2 ruim';$('mk-erro').textContent='Digite um código válido.';return}
  $('mk-erro').className='nota2';$('mk-erro').textContent='';manda({a:'mkconectar',codigo:cod});$('mk-codigo').value='';
}
$('mk-conectar').onclick=()=>mkConectar(comoCodigo($('mk-codigo').value));
$('mk-codigo').onkeydown=e=>{if(e.key==='Enter')$('mk-conectar').onclick()};
$('mk-desligar').onclick=()=>manda({a:'desconectar'});
function mkRapidos(){
  const r=$('mk-rapidos'),salvos=(pcs||[]).filter(p=>p.codigo);
  r.replaceChildren(...salvos.map(p=>{
    const b=el('button','leve',p.nome||espaca(p.codigo.replace(/-/g,'')));
    b.onclick=()=>mkConectar(p.codigo);return b;
  }));
}
function mickeyEstado(m){
  if(m.fase==='erro'){$('mk-erro').className='nota2 ruim';$('mk-erro').textContent='Não deu: '+(m.erro||'tente de novo');mkFase='';return}
  mkFase=m.fase;mostrarMickey();
}
function mostrarMickey(){
  const s=est.saida, on=!!(s&&s.mickey);
  $('mk-connfora').hidden=on;$('mk-conndentro').hidden=!on;
  mkPosEu();
  if(on){
    if(!mkViz){mkViz=mkCriaViz(s.nome,true);$('mk-canvas').append(mkViz)}
    if(!mkViz.classList.contains('pegando')&&!mkStaged)mkColoca(mkViz,s.borda||'d');
    mkMostraSalvar();
    const lado={d:'à direita',e:'à esquerda',c:'em cima',b:'embaixo'}[s.borda]||'ao lado';
    if(mkFase==='aguardando'){$('mk-nome').textContent='Conectando com '+(s.nome||'o outro PC');$('mk-dica').textContent='Esperando o outro aceitar com Controlar…'}
    else{$('mk-nome').textContent='Compartilhando com '+(s.nome||'o outro PC');$('mk-dica').textContent='O cursor passa '+lado+'. Arraste pra mudar. Pause traz de volta.'}
  }else{mkFase='';mkStaged='';$('mk-salvar').hidden=true;if(mkViz){mkViz.remove();mkViz=null}mkRapidos()}
}
window.addEventListener('resize',()=>{if(!$('p3').hidden)mostrarMickey()});
$('cancelar').onclick=()=>{if(est.saida)manda({a:'desconectar'});else{erro='';mostrar()}};
$('sempre').onchange=e=>{$('sempre').disabled=true;manda({a:'sempre',v:e.target.checked})};
$('buscaratt').onclick=()=>manda({a:'atualizar'});
function att(m){const b=$('buscaratt'),s=$('attstatus');
  if(m.fase==='checando'){b.disabled=true;s.className='nota2';s.textContent='Procurando no GitHub…'}
  else if(m.fase==='atual'){b.disabled=false;s.className='nota2';s.textContent='Você já está na versão mais nova.'}
  else if(m.fase==='instalando'){s.className='nota2';s.textContent='Baixando a versão '+m.versao+'. O Rifty vai reiniciar sozinho.'}
  else if(m.fase==='erro'){b.disabled=false;s.className='nota2 ruim';s.textContent='Não deu para atualizar: '+(m.erro||'tente de novo')}}
$('normal').onchange=e=>manda({a:'opcao',nome:'normal',v:e.target.checked});
$('avisarsenha').onchange=e=>manda({a:'opcao',nome:'avisarSenha',v:e.target.checked});
const abrirSenha=()=>{$('nova').value='';$('esenha').textContent='';$('dsenha').showModal();$('nova').focus()};
$('comsenha').onchange=e=>{if(e.target.checked){e.target.checked=false;abrirSenha()}else manda({a:'senha',senha:''})};
$('mudar').onclick=abrirSenha;
$('fsenha').onsubmit=e=>{e.preventDefault();
  if([...$('nova').value].length<8){$('esenha').textContent='A senha precisa ter pelo menos 8 caracteres.';return}
  manda({a:'senha',senha:$('nova').value})};
function ajuste(m){
  const t=m.erro&&m.erro[0].toUpperCase()+m.erro.slice(1)+'.';
  if(m.qual==='sempre'){$('sempre').disabled=false;$('tsempre').textContent=m.erro?'Não deu certo: '+m.erro:est.sempre?'O Rifty vai iniciar quando você entrar na sua conta.':'O Rifty só vai iniciar quando você o abrir.'}
  else if(m.qual==='normal'||m.qual==='avisarSenha')$('enormal').textContent=t||'';
  else if(m.qual==='pc'){if(t)$('epc').textContent=t;else if($('dpc').open)$('dpc').close()}
  else if(m.qual==='grupo'){if(t)$('egrupo').textContent=t;else if($('dgrupo').open)$('dgrupo').close()}
  else if(m.qual==='senha'){if(t)$('esenha').textContent=t;else{$('dsenha').close();$('nova').value=''}}
}
for(const b of document.querySelectorAll('.ver')){
  b.append(svg('M1.500 8S3.800 3.500 8 3.500 14.500 8 14.500 8 12.200 12.500 8 12.500 1.500 8 1.500 8zM10 8a2 2 0 1 1-4 0 2 2 0 0 1 4 0z'));
  const c=b.previousElementSibling,p=v=>{c.type=v?'text':'password';b.setAttribute('aria-pressed',v);b.setAttribute('aria-label',v?'Esconder a senha':'Mostrar a senha')};p(false);
  b.onclick=()=>{p(c.type==='password');c.focus()};
}
for(const b of document.querySelectorAll('dialog .fechar'))b.onclick=()=>b.closest('dialog').close();
$('expulsar').onclick=()=>manda({a:'expulsar'});
for(const b of document.querySelectorAll('.copiar'))b.onclick=async()=>{const r=t=>b.lastChild.textContent=t;try{await navigator.clipboard.writeText(est.codigo);r('Copiado');setTimeout(()=>r('Copiar'),1500)}catch{r('Não copiou')}};
$('pedido').oncancel=e=>e.preventDefault();
for(const b of $('pedido').querySelectorAll('button'))b.onclick=()=>manda({a:'responder',v:!!b.dataset.v,controle:!!b.dataset.c});
const abas=[$('aba1'),$('aba3'),$('aba2')];
abas.forEach((a,i)=>{
  a.onclick=()=>{abas.forEach(b=>{const s=b===a;b.setAttribute('aria-selected',s);b.tabIndex=s?0:-1;$(b.getAttribute('aria-controls')).hidden=!s});if(a===$('aba3'))mostrarMickey()};
  a.onkeydown=e=>{if(e.key==='ArrowRight'||e.key==='ArrowLeft'){const o=abas[1-i];o.click();o.focus()}};
});
