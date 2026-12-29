/* ---- imagem ---- */
const qualidade=()=>cmd({t:'qualidade',c:$('quali').value,v:true}); /* v: esta tela entende PNG */
const ponteiros=/^(default|text|wait|crosshair|(nwse|nesw|ew|ns)-resize|move|not-allowed|pointer|progress|help|grab|grabbing)$/;
let fila=Promise.resolve();
async function pintar(b){
  const d=new DataView(b), n=d.getUint32(0), w=d.getUint16(4), h=d.getUint16(6), q=d.getUint16(8);
  let o=10;const ps=[];
  for(let i=0;i<q;i++){
    const x=d.getUint16(o),y=d.getUint16(o+2),t=d.getUint32(o+8);o+=12;
    ps.push(createImageBitmap(new Blob([new Uint8Array(b,o,t)],{type:d.getUint8(o)===0x89?'image/png':'image/jpeg'})).then(m=>[m,x,y]));o+=t;
  }
  try{
    const ms=await Promise.all(ps);
    if(tela.width!==w||tela.height!==h){tela.width=w;tela.height=h;encaixar()}
    for(const [m,x,y] of ms){g.drawImage(m,x,y);m.close()}
  }finally{cmd({t:'ack',n})}
}

/* ---- encaixe: a imagem se adapta a qualquer tamanho de tela ---- */
let reduzido=false; /* a tela de lá é bem maior que a daqui: vem na metade do tamanho, mais leve e legível */
function reduzir(k){
  const m=(est.saida&&est.saida.telas||[])[+$('monitor').value||0];if(!m||!vendo)return;
  const razao=k?k*tela.width/m.w:1,quer=$('exibicao').value!=='real'&&$('quali').value!=='nitido'&&zoom===1&&razao<=(reduzido?.62:.56);
  if(quer!==reduzido){reduzido=quer;cmd({t:'reduzir',v:quer})}
}
let zoom=1, meioX=.5, meioY=.5, sobraX=0, sobraY=0; /* meio: que ponto da imagem fica no centro quando ela não cabe */
function encaixar(){
  const p=$('palco'),W=p.clientWidth,H=p.clientHeight,d=devicePixelRatio||1,w=tela.width,h=tela.height;
  if(!W||!H)return;
  let cw,ch,k=0; /* k: pontos da tela daqui para cada ponto de lá */
  const natural=Math.min(W*d/w,H*d/h),la=(est.saida&&est.saida.telas||[])[+$('monitor').value||0],meia=!!la&&Math.abs(la.w-2*w)<2; /* ainda chega pela metade: já ocupa o tamanho certo */
  if($('exibicao').value==='real')k=meia?2:1;
  else if($('exibicao').value==='ajustar'){
    k=natural;
    const n=Math.round(k);if(n&&Math.abs(k-n)<.015*n)k=n; /* quase igual: fica exato, e o texto, nítido */
  }
  reduzir(natural);
  if(k){k*=zoom;cw=w*k/d;ch=h*k/d}else{cw=W*zoom;ch=H*zoom}
  sobraX=cw-W;sobraY=ch-H;
  const pos=(s,m,T,t)=>Math.round((s>0?Math.min(0,Math.max(-s,T/2-m*t)):-s/2)*d)/d; /* em ponto inteiro, para não borrar */
  Object.assign(tela.style,{width:cw+'px',height:ch+'px',left:pos(sobraX,meioX,W,cw)+'px',top:pos(sobraY,meioY,H,ch)+'px',imageRendering:!meia&&k>=2&&Number.isInteger(k)?'pixelated':'auto'});
}
/* a imagem maior que a janela desliza junto com o mouse: todo canto fica ao alcance */
function deslizar(e){
  if(sobraX<=0&&sobraY<=0||zoom!==1)return;
  const r=$('palco').getBoundingClientRect(),f=(v,a,t)=>{const m=Math.min(48,t/6);return Math.max(0,Math.min(1,(v-a-m)/(t-2*m)))};
  const x=f(e.clientX,r.left,r.width),y=f(e.clientY,r.top,r.height),cw=r.width+sobraX,ch=r.height+sobraY;
  meioX=(r.width/2+x*Math.max(0,sobraX))/cw;meioY=(r.height/2+y*Math.max(0,sobraY))/ch;encaixar();
}
new ResizeObserver(encaixar).observe($('palco'));
$('exibicao').onchange=()=>{zoom=1;meioX=meioY=.5;encaixar();manda({a:'pref',nome:'exibicao',texto:$('exibicao').value});tela.focus()};

/* ---- mouse ---- */
let mx=-1,my=-1,sujo=false;
const usa=()=>vendo&&controla;
function pos(e){
  const r=tela.getBoundingClientRect(),f=(v,a,t)=>Math.max(0,Math.min(65535,Math.round((v-a)/t*65535)));
  mx=f(e.clientX,r.left,r.width);my=f(e.clientY,r.top,r.height);
}
function moverJa(){if(sujo){sujo=false;cmd({t:'mover',x:mx,y:my})}}
const dedo=e=>e.pointerType==='touch';
/* desliza antes de calcular a posição, e também com o mouse na sobra preta em volta */
$('palco').addEventListener('pointermove',e=>{if(vendo&&!dedo(e))deslizar(e)},true);
tela.addEventListener('pointermove',e=>{if(dedo(e))return tocando(e);if(!usa())return;pos(e);if(!sujo){sujo=true;requestAnimationFrame(moverJa)}});
/* pointerdown não pode ser cancelado: isso faz o navegador engolir mousedown e mouseup, ou seja, o clique */
tela.addEventListener('pointerdown',e=>{if(dedo(e))return tocou(e);if(usa())tela.setPointerCapture(e.pointerId)});
const soVer=()=>dica('Aqui você só vê a tela. Para controlar, desconecte, peça de novo e combine para escolherem "Ver e controlar" no outro computador.');
tela.addEventListener('mousedown',e=>{
  e.preventDefault();tela.focus();
  if(vendo&&!controla)return soVer();
  if(!usa()||e.button>2)return;
  pos(e);sujo=true;moverJa();cmd({t:'botao',b:e.button,v:true});
});
addEventListener('mouseup',e=>{if(!usa()||e.button>2)return;moverJa();cmd({t:'botao',b:e.button,v:false})});
tela.addEventListener('auxclick',e=>e.preventDefault());
tela.addEventListener('contextmenu',e=>e.preventDefault());
let rx=0,ry=0;
function rodar(dx,dy){
  rx+=dx;ry+=dy;const x=Math.trunc(rx),y=Math.trunc(ry);
  if(x||y){rx-=x;ry-=y;cmd({t:'roda',x,y})}
}
tela.addEventListener('wheel',e=>{
  if(!usa())return;e.preventDefault();
  const k=e.deltaMode===1?1/3:e.deltaMode===2?1:1/100;rodar(e.deltaX*k,e.deltaY*k);
},{passive:false});

/* ---- dedos: toque clica, segurar é o botão direito, arrastar arrasta, dois dedos rolam ou dão zoom ---- */
const dedos=new Map();let gesto=null;
const botao=(b,v)=>cmd({t:'botao',b,v});
function apontar(x,y){pos({clientX:x,clientY:y});sujo=true;moverJa()}
function par(){const [a,b]=[...dedos.values()];return {d:Math.hypot(a.x-b.x,a.y-b.y),x:(a.x+b.x)/2,y:(a.y+b.y)/2}}
function tocou(e){
  tela.focus();tela.setPointerCapture(e.pointerId);dedos.set(e.pointerId,{x:e.clientX,y:e.clientY});
  if(dedos.size===1){
    gesto={tipo:'',x:e.clientX,y:e.clientY};
    if(controla)gesto.espera=setTimeout(()=>{if(gesto&&!gesto.tipo){gesto.tipo='direito';apontar(gesto.x,gesto.y);botao(2,true);botao(2,false);navigator.vibrate&&navigator.vibrate(20)}},550);
  }else if(dedos.size===2&&gesto){
    clearTimeout(gesto.espera);if(gesto.tipo==='arrasta')botao(0,false);
    gesto={tipo:'dois',...par(),z:zoom,mx:meioX,my:meioY};
  }
}
function tocando(e){
  const p=dedos.get(e.pointerId);if(!p||!gesto)return;p.x=e.clientX;p.y=e.clientY;
  if(gesto.tipo==='dois'&&dedos.size===2){
    const n=par(),r=tela.getBoundingClientRect();
    if(Math.abs(n.d-gesto.d)>24||gesto.pinca||zoom>1){
      gesto.pinca=true;zoom=Math.max(1,Math.min(5,gesto.z*n.d/gesto.d));
      if(zoom<1.04)zoom=1;
      gesto.mx-=(n.x-gesto.x)/r.width;gesto.my-=(n.y-gesto.y)/r.height;gesto.x=n.x;gesto.y=n.y;
      meioX=gesto.mx=Math.max(0,Math.min(1,gesto.mx));meioY=gesto.my=Math.max(0,Math.min(1,gesto.my));encaixar();
    }else if(controla){rodar((gesto.x-n.x)/40,(gesto.y-n.y)/40);gesto.x=n.x;gesto.y=n.y}
    return;
  }
  if(!gesto.tipo&&Math.hypot(p.x-gesto.x,p.y-gesto.y)>9){
    clearTimeout(gesto.espera);gesto.tipo=controla?'arrasta':'nada';
    if(controla){apontar(gesto.x,gesto.y);botao(0,true)}
  }
  if(gesto.tipo==='arrasta'){pos(e);if(!sujo){sujo=true;requestAnimationFrame(moverJa)}}
}
function soltou(e){
  if(!dedos.delete(e.pointerId)||!gesto)return;clearTimeout(gesto.espera);
  if(gesto.tipo==='arrasta'){moverJa();botao(0,false)}
  else if(!gesto.tipo&&e.type==='pointerup'){if(controla){apontar(gesto.x,gesto.y);botao(0,true);botao(0,false)}else soVer()}
  if(!dedos.size)gesto=null;else gesto.tipo=gesto.tipo==='dois'?'dois':'nada';
}
tela.addEventListener('pointerup',e=>{if(dedo(e))soltou(e)});
tela.addEventListener('pointercancel',e=>{if(dedo(e))soltou(e)});
tela.addEventListener('touchend',e=>e.preventDefault(),{passive:false}); /* senão o navegador repete o toque como clique */

/* ---- teclado ---- */
const mandaTecla=(c,v)=>cmd({t:'tecla',c,v});
/* No Windows, AltGr chega como Ctrl+Alt. Para um Linux isso vira um atalho, e "/" ou "?" não saem.
   O Ctrl espera um instante: se vier um AltGr colado nele, era de mentira. */
const noWindows=/Win/.test(navigator.userAgentData?.platform||navigator.platform);
let ctrlEspera=0;
function soltarCtrl(){if(ctrlEspera){clearTimeout(ctrlEspera);ctrlEspera=0;mandaTecla('ControlLeft',true)}}
const tecla=v=>e=>{
  if(!usa()||document.activeElement!==tela)return;
  e.preventDefault();e.stopPropagation();
  if(v&&e.ctrlKey&&e.altKey&&e.code==='Home'){soltar();mostrarBarra(true);$('sair').focus();return} /* saída pelo teclado, como no RDP */
  if(!e.code)return;
  if(noWindows&&est.saida.so==='Linux'){
    if(v&&e.code==='ControlLeft'&&!e.repeat){ctrlEspera=setTimeout(soltarCtrl,40);return}
    if(v&&e.code==='AltRight'&&ctrlEspera){clearTimeout(ctrlEspera);ctrlEspera=0}
    else soltarCtrl();
  }
  mandaTecla(e.code,v);
};
addEventListener('keydown',tecla(true),true);addEventListener('keyup',tecla(false),true);
const soltar=()=>{clearTimeout(ctrlEspera);ctrlEspera=0;if(vendo)cmd({t:'soltar'})};
addEventListener('blur',soltar);tela.addEventListener('blur',soltar);

/* ---- tela cheia ---- */
let barraT=0,entraT=0,avisouBarra=false;
const cheia=()=>document.fullscreenElement===$('visor');
function mostrarBarra(sim,tempo){
  clearTimeout(barraT);$('visor').classList.toggle('combarra',sim);
  if(sim&&tempo)barraT=setTimeout(()=>{if(!ocupada())mostrarBarra(false);else mostrarBarra(true,900)},tempo);
}
const ocupada=()=>$('barra').matches(':hover')||$('barra').contains(document.activeElement);
$('visor').addEventListener('pointermove',e=>{
  if(!cheia()||dedo(e))return;
  const r=$('visor').getBoundingClientRect(),perto=e.clientY<=2&&Math.abs(e.clientX-r.width/2)<r.width*.3;
  if(perto){if(!entraT&&!e.buttons)entraT=setTimeout(()=>{entraT=0;mostrarBarra(true,1500)},160)}else if(entraT){clearTimeout(entraT);entraT=0}
  if($('visor').classList.contains('combarra')&&e.clientY>$('barra').offsetHeight+30&&!$('barra').contains(document.activeElement))mostrarBarra(false);
});
$('puxador').onpointerenter=e=>{if(!dedo(e)&&!e.buttons)mostrarBarra(true,1500)};
$('puxador').onclick=()=>mostrarBarra(true,4000);
$('barra').addEventListener('keydown',e=>{if(e.key==='Escape'){e.preventDefault();tela.focus();if(cheia())mostrarBarra(false)}});
$('barra').addEventListener('change',()=>{if(cheia())mostrarBarra(true,1200)});
$('cheia').onclick=async()=>{
  if(document.fullscreenElement)return document.exitFullscreen();
  try{await $('visor').requestFullscreen({navigationUI:'hide'})}catch{return dica('O navegador não deixou usar a tela cheia. Tente a tecla F11.')}
  /* no Chrome e no Edge, em tela cheia, Alt+Tab, Esc e a tecla Windows também vão para o outro PC */
  if(controla&&navigator.keyboard&&navigator.keyboard.lock)navigator.keyboard.lock().catch(()=>{});
};
document.addEventListener('fullscreenchange',()=>{
  const c=cheia();$('visor').classList.toggle('cheia',c);$('cheia').lastElementChild.textContent=c?'Sair da tela cheia':'Tela cheia';$('cheia').title=c?'Sair da tela cheia':'Tela cheia';
  if(!c&&navigator.keyboard&&navigator.keyboard.unlock)navigator.keyboard.unlock();
  (c?$('visor'):document.body).append($('avisos'),$('menu')); /* fora da tela cheia eles não apareceriam */
  zoom=1;encaixar();if(vendo)tela.focus();
  if(c){mostrarBarra(true,2200);if(!avisouBarra){avisouBarra=true;dica('Encoste o mouse no topo da tela para ver os botões.')}}else mostrarBarra(false);
});

/* ---- chat com o outro computador ---- */
let recadoT=0;
/* o visor continua na tela, com a última imagem, enquanto a conexão tenta voltar */
$('cancela').onclick=()=>manda({a:'desconectar'});
function limparTela(){tela.width=16;tela.height=9;tela.style.cursor='';reduzido=false;encaixar()}
const chat=criarChat($('chat'),{lado:'saida',manda,
  aoFechar:()=>{$('conversar').setAttribute('aria-pressed',false);encaixar();bolhaChat();if(vendo)tela.focus()},
  aoMudar:e=>{novasDele=e.novas;titulo();$('novas').textContent=e.novas>9?'9+':e.novas;$('novas').hidden=!e.novas;if(!e.novas)$('recado').hidden=true;bolhaChat()},
  aoChegar:(nome,t)=>{if(chat.aberto)return;const r=$('recado');r.querySelector('i').textContent=(nome.trim()[0]||'?').toUpperCase();r.querySelector('b').textContent=nome;r.querySelector('small').textContent=t;
    r.hidden=true;void r.offsetWidth;r.hidden=false;clearTimeout(recadoT);recadoT=setTimeout(()=>{r.hidden=true;bolhaChat()},9000);bolhaChat()}});
function abrirChat(){$('recado').hidden=true;$('conversar').setAttribute('aria-pressed',true);chat.abrir();bolhaChat();encaixar()}
/* bolinha flutuante: fica no canto quando o chat já começou e foi fechado, para reabrir num toque.
   Enquanto o aviso de mensagem nova está na tela, ela cede o lugar (o aviso já reabre o chat). */
function bolhaChat(){
  // A bolinha nativa (na ilha) cuida disso; a bolinha na página é só reserva,
  // para quando não dá para desenhar a ilha por cima das janelas (est.semTela).
  const mostra=est&&est.semTela&&vendo&&!chat.aberto&&chat.comecou&&$('recado').hidden;
  $('bolha').hidden=!mostra;
  const i=$('bolha').querySelector('i');i.textContent=novasDele>9?'9+':novasDele;i.hidden=!novasDele;
}
$('bolha').onclick=abrirChat;
$('conversar').onclick=()=>chat.aberto?chat.fechar():abrirChat();
$('recado').onclick=abrirChat;

/* ---- arquivos ---- */
const tam=b=>{const u=['B','KB','MB','GB','TB'];let i=0;while(b>=1000&&i<4){b/=1024;i++}return (i&&b<10?b.toFixed(1):Math.round(b)).toString().replace('.',',')+' '+u[i]};
async function deEntrada(e,pai,l){
  if(e.isFile){const f=await new Promise((s,n)=>e.file(s,n));l.push([pai+f.name,f])}
  else{l.push([pai+e.name,null]);const r=e.createReader();for(;;){const x=await new Promise((s,n)=>r.readEntries(s,n));if(!x.length)break;for(const y of x)await deEntrada(y,pai+e.name+'/',l)}}
}
async function enviar(l){
  if(!l.length)return;
  const cab=o=>{const j=new TextEncoder().encode(JSON.stringify(o)),n=new Uint8Array(4);new DataView(n.buffer).setUint32(0,j.length);return [n,j]};
  const topo=[...new Set(l.map(([c])=>c.split('/')[0]))];
  const p=cab({nome:topo.length===1?topo[0]:topo.length+' itens',n:l.length,total:l.reduce((s,[,f])=>s+(f?f.size:0),0)});
  for(const [c,f] of l){p.push(...cab({c,t:f?f.size:0,p:!f}));if(f)p.push(f)}
  try{const r=await fetch('enviar',{method:'POST',body:new Blob(p)});if(r.status===409)dica('O Rifty do outro computador é antigo e não aceita arquivos. Atualize ele.')}catch(e){/* o motivo chega pelo aviso */}
}
$('arquivos').onclick=()=>$('escolher').click();
$('escolher').onchange=e=>{enviar([...e.target.files].map(f=>[f.name,f]));e.target.value='';tela.focus()};
let dentro=0;const temArq=e=>vendo&&e.dataTransfer&&[...e.dataTransfer.types].includes('Files');
addEventListener('dragenter',e=>{if(temArq(e)){e.preventDefault();dentro++;$('largar').hidden=!est.saida.arq}});
addEventListener('dragleave',e=>{if(temArq(e)&&--dentro<=0){dentro=0;$('largar').hidden=true}});
addEventListener('dragover',e=>{if(e.dataTransfer)e.preventDefault()});
addEventListener('drop',async e=>{
  e.preventDefault();dentro=0;$('largar').hidden=true;
  if(!temArq(e))return;
  if(!est.saida.arq)return dica(controla?'O Rifty do outro computador é antigo e não aceita arquivos. Atualize ele.':'Para enviar arquivos, o outro computador precisa liberar o controle.');
  const es=[...e.dataTransfer.items].map(i=>i.webkitGetAsEntry&&i.webkitGetAsEntry()).filter(Boolean),fs=[...e.dataTransfer.files],l=[];
  try{if(es.length)for(const x of es)await deEntrada(x,'',l);else l.push(...fs.map(f=>[f.name,f]))}catch{return dica('Não consegui ler esses arquivos.')}
  enviar(l);tela.focus();
});
const cartoes={};
function cartao(k){
  let c=cartoes[k];if(c)return c;
  c={e:el('div','aviso'),b:el('b'),p:el('p'),t:el('div','trilho'),x:el('button','baixo leve so'),ini:performance.now()};
  const l=el('div','l');c.x.append(svg('M4 4l8 8M12 4l-8 8'));c.x.setAttribute('aria-label','Fechar');c.t.append(el('i'));l.append(c.b,c.x);c.e.append(l,c.p,c.t);
  c.fecha=()=>{c.e.remove();delete cartoes[k]};c.x.onclick=c.fecha;cartoes[k]=c;$('avisos').append(c.e);return c;
}
const ini={};
function transf(m){
  const k=m.dir+m.id, leve=m.tipo!=='arquivos', ida=m.dir==='envio';
  ini[k]=ini[k]||performance.now();
  if(leve&&m.estado!=='erro'&&performance.now()-ini[k]<600&&!cartoes[k]){if(m.estado==='pronto')delete ini[k];return}
  const c=cartao(k);
  if(m.estado==='andando'){
    const s=(performance.now()-ini[k])/1000,v=m.feito/Math.max(s,.2);
    c.b.textContent=(ida?'Enviando ':'Trazendo ')+m.nome;c.p.textContent=tam(m.feito)+' de '+tam(m.total)+(m.feito?', '+tam(v)+'/s':'');
    c.t.firstChild.style.width=(m.total?m.feito/m.total*100:0)+'%';c.x.onclick=()=>manda({a:'cancelarArq',n:m.id});c.x.setAttribute('aria-label','Cancelar');
  }else{
    delete ini[k];c.t.hidden=true;c.x.onclick=c.fecha;
    c.b.textContent=m.nome;
    c.p.textContent=m.estado==='erro'?(m.texto==='cancelado'?'Cancelado.':'Não deu certo: '+m.texto+'.'):!ida?'Pronto. Use Ctrl+V para colar neste computador.':m.motivo==='enviar'?'Enviado. Está em Downloads do outro computador.':'Colado no outro computador.';
    setTimeout(c.fecha,m.estado==='erro'?9000:5000);
  }
}
function oferta(m){
  const c=cartao('oferta');c.t.hidden=true;c.b.textContent=m.nome;c.p.textContent='Copiado no outro computador, '+tam(m.total)+'. ';
  const b=el('button','texto','Trazer para cá');b.onclick=()=>{manda({a:'trazer'});c.fecha()};c.p.append(b);
}

/* ---- botões do visor ---- */
$('monitor').onchange=e=>{cmd({t:'monitor',n:+e.target.value});tela.focus()};
$('quali').onchange=()=>{qualidade();manda({a:'pref',nome:'quali',texto:$('quali').value});encaixar();tela.focus()}; /* nítido desliga o meio-resolução */
const combina=(...ts)=>()=>{for(const c of ts)mandaTecla(c,true);for(const c of ts.reverse())mandaTecla(c,false);tela.focus()};
/* combinações que este computador engoliria antes de chegarem lá */
$('cad').onclick=()=>{
  const win=est.saida&&est.saida.so==='Windows';
  menu($('cad'),[...(win?[['Gerenciador de Tarefas',combina('ControlLeft','ShiftLeft','Escape')],['Menu Iniciar',combina('MetaLeft')],['Executar (Win+R)',combina('MetaLeft','KeyR')],['Arquivos (Win+E)',combina('MetaLeft','KeyE')],['Mostrar a área de trabalho',combina('MetaLeft','KeyD')]]
    :[['Ctrl+Alt+Del',combina('ControlLeft','AltLeft','Delete')],['Tecla Super',combina('MetaLeft')]]),0,
    ['Alt+Tab',combina('AltLeft','Tab')],['Fechar a janela (Alt+F4)',combina('AltLeft','F4')],['Print Screen',combina('PrintScreen')],['Esc',combina('Escape')]]);
};
