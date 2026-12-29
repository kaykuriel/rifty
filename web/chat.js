/* Conversa por mensagens. O painel usa dos dois lados; conversa.html usa sozinha. */
const carinhas='👍 👋 🙏 👏 😀 😂 😊 😉 😍 😅 🤔 😮 😢 😴 👀 💪 ✅ ❌ ⏳ ⚠️ ❤️ 🎉 🔥 ⭐ ☕ 🔒 🔑 📎 🖥️ 🖨️ 🚀 👎'.split(' ');

function criarChat(raiz,{lado,manda,aoFechar,aoMudar,aoChegar,encerrar}){
  const no=(t,c,x)=>{const e=document.createElement(t);if(c)e.className=c;if(x!=null)e.textContent=x;return e};
  const fig=d=>{const s=document.createElementNS('http://www.w3.org/2000/svg','svg'),p=document.createElementNS('http://www.w3.org/2000/svg','path');s.setAttribute('viewBox','0 0 16 16');p.setAttribute('d',d);s.append(p);return s};
  const botao=(c,nome,d,f)=>{const b=no('button',c);b.type='button';b.setAttribute('aria-label',nome);b.title=nome;b.append(fig(d));b.onclick=f;return b};
  let e={com:'',ativo:false,entregue:0,visto:0,novas:0},l=[],aberto=false,lia=false,relogio;

  raiz.classList.add('chat');
  const cab=no('div','cab'),quem=no('div','quem'),nome=no('b',null,'Chat'),sub=no('small'),msgs=no('div','msgs'),pontos=no('div','m dele pontos');
  const form=no('form'),texto=no('textarea'),envia=no('button','forte redondo'),descer=no('button','descer','Mensagem nova'),grade=no('div','carinhas');
  /* cabeçalho discreto: só o ícone do chat e "Chat" — sem nome de pessoa e sem botão de encerrar acesso */
  const ico=fig('M5 2.500h6A2.500 2.500 0 0 1 13.500 5v3.500A2.500 2.500 0 0 1 11 11H7.500L4.500 13.500V11A2.500 2.500 0 0 1 2.500 8.500V5A2.500 2.500 0 0 1 5 2.500z');ico.setAttribute('class','ico');ico.setAttribute('aria-hidden','true');
  quem.append(nome,sub);cab.append(ico,quem);
  if(aoFechar)cab.append(botao('leve so','Fechar o chat','M4 4l8 8M12 4l-8 8',()=>api.fechar()));
  msgs.setAttribute('role','log');msgs.setAttribute('aria-live','polite');msgs.setAttribute('aria-label','Mensagens');msgs.tabIndex=0;
  pontos.append(no('i'),no('i'),no('i'));pontos.setAttribute('aria-label','Digitando');
  texto.rows=1;texto.maxLength=4000;texto.setAttribute('aria-label','Mensagem');
  envia.setAttribute('aria-label','Enviar');envia.title='Enviar';envia.append(fig('M8 13V3.500M3.800 7.500L8 3.300l4.200 4.200'));
  descer.type='button';descer.hidden=true;descer.onclick=()=>aoFim(true);
  grade.hidden=true;grade.setAttribute('role','group');grade.setAttribute('aria-label','Emojis');
  for(const c of carinhas){const b=no('button','',c);b.type='button';b.onclick=()=>{texto.setRangeText(c,texto.selectionStart,texto.selectionEnd,'end');grade.hidden=true;texto.focus();medir()};grade.append(b)}
  const abre=botao('leve redondo','Emojis','M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12zM5.700 9.600a2.800 2.800 0 0 0 4.600 0M6 6.400h.01M10 6.400h.01',()=>{grade.hidden=!grade.hidden;if(!grade.hidden)grade.firstChild.focus()});
  form.append(abre,texto,envia);raiz.replaceChildren(cab,msgs,descer,grade,form);
  addEventListener('pointerdown',x=>{if(!grade.hidden&&!grade.contains(x.target)&&!abre.contains(x.target))grade.hidden=true});

  /* links viram links; o resto é sempre texto puro */
  function rechear(b,t){
    let i=0;
    for(const m of t.matchAll(/https?:\/\/[^\s<>"]+/g)){
      const u=m[0].replace(/[.,;:!?)\]}'"]+$/,'');b.append(t.slice(i,m.index));
      const a=no('a','',u);a.href=u;a.target='_blank';a.rel='noopener noreferrer';b.append(a);i=m.index+u.length;
    }
    b.append(t.slice(i));
  }
  const soFigura=t=>t.length<16&&/^(\p{Extended_Pictographic}(\uFE0F|\u200D\p{Extended_Pictographic}|\p{Emoji_Modifier})*\s*){1,3}$/u.test(t);
  const hora=h=>new Date(h).toLocaleTimeString('pt-BR',{hour:'2-digit',minute:'2-digit'});
  const colado=()=>msgs.scrollHeight-msgs.scrollTop-msgs.clientHeight<90;
  function aoFim(suave){msgs.scrollTo({top:msgs.scrollHeight,behavior:suave?'smooth':'auto'});descer.hidden=true}
  msgs.onscroll=()=>{if(colado())descer.hidden=true};

  /* a hora vai embaixo da última mensagem de cada sequência */
  const junto=(a,b)=>a&&b&&a.eu===b.eu&&b.h-a.h<18e4;
  function pinta(m,i,nova){
    const b=no('div','m '+(m.eu?'eu':'dele')+(junto(l[i-1],m)?'':' ini')+(nova?' nova':'')+(soFigura(m.c)?' figura':''));
    rechear(b,m.c);return b;
  }
  function legenda(m){
    const ultima=m.eu&&l.findLast(x=>x.eu)===m;
    return hora(m.h)+(ultima?m.n<=e.visto?', vista':m.n<=e.entregue?', entregue':', enviando':'');
  }
  function tudo(){
    const f=[];
    l.forEach((m,i)=>{f.push(pinta(m,i));if(!junto(m,l[i+1])){const h=no('div','hora'+(m.eu?' minha':''),legenda(m));f.push(h)}});
    if(!l.length){const n=no('div','nada');n.append(no('b','','Converse pelo chat'),no('p','',lado==='saida'?'A mensagem aparece na tela do outro computador, mesmo com o navegador fechado lá.':'Escreva para quem está acessando este computador.'));f.push(n)}
    msgs.replaceChildren(...f);aoFim();
  }
  function soma(m){
    const perto=colado();l.push(m);if(l.length>500)l.shift();
    msgs.querySelector('.nada')?.remove();pontos.remove();
    const i=l.length-1,ant=msgs.lastElementChild;
    if(ant&&ant.classList.contains('hora')&&(junto(l[i-1],m)))ant.remove();
    msgs.append(pinta(m,i,true),no('div','hora'+(m.eu?' minha':''),''));legendas();
    if(perto||m.eu)aoFim(true);else descer.hidden=false;
  }
  function legendas(){ /* refaz só as horas: o estado de entrega muda, as mensagens não */
    const hs=msgs.querySelectorAll('.hora');let k=0;
    l.forEach((m,i)=>{if(!junto(m,l[i+1])&&hs[k])hs[k++].textContent=legenda(m)});
  }
  function mostra(){
    raiz.classList.toggle('ativo',e.ativo);
    sub.textContent=e.digitando?'digitando…':''; /* status mínimo; o resto vai no campo de escrever */
    texto.disabled=envia.disabled=abre.disabled=!e.ativo;texto.placeholder=e.ativo?'Escreva uma mensagem':'Disponível durante um acesso';
    if(aoMudar)aoMudar(e);
  }
  function lendo(){const v=aberto&&document.visibilityState==='visible'&&document.hasFocus();if(v!==lia){lia=v;manda({a:'lendo',lado,v})}}
  for(const x of ['focus','blur','visibilitychange'])(x==='visibilitychange'?document:window).addEventListener(x,()=>setTimeout(lendo));

  function medir(){if(!CSS.supports('field-sizing','content')){texto.style.height='40px';texto.style.height=Math.min(130,texto.scrollHeight+2)+'px'}}
  texto.oninput=()=>{medir();if(texto.value.trim())manda({a:'digitando',lado})};
  texto.onkeydown=x=>{if(x.key==='Enter'&&!x.shiftKey&&!x.isComposing){x.preventDefault();form.requestSubmit()}};
  form.onsubmit=x=>{x.preventDefault();const t=texto.value.trim();if(!t||!e.ativo)return;manda({a:'chat',lado,texto:t});texto.value='';medir();texto.focus()};
  raiz.addEventListener('keydown',x=>{if(x.key!=='Escape')return;x.stopPropagation();if(!grade.hidden){grade.hidden=true;abre.focus()}else if(aoFechar)api.fechar()});

  const api={
    /* devolve verdadeiro se a mensagem do servidor era daqui */
    receber(m){
      if(m.lado!==lado)return false;
      if(m.t==='chat'){if(l.some(x=>x.n===m.m.n&&x.eu===m.m.eu&&x.h===m.m.h))return true; /* já veio junto com a lista */
        soma(m.m);if(!m.m.eu){clearTimeout(relogio);e.digitando=false;mostra();if(!lia&&aoChegar)aoChegar(e.com,m.m.c)}return true}
      if(m.t==='chatErro'){sub.textContent=m.texto[0].toUpperCase()+m.texto.slice(1);if(aberto&&!texto.value){texto.value=m.volta||'';medir()}return true}
      if(m.t!=='chatEstado')return false;
      const voltou=!e.ativo&&m.ativo;e=m;
      if(m.l){l=m.l;tudo()}else legendas();
      clearTimeout(relogio);
      if(m.digitando){const p=colado();msgs.append(pontos);if(p)aoFim();relogio=setTimeout(()=>{pontos.remove();e.digitando=false;mostra()},3500)}else pontos.remove();
      mostra();if(voltou&&aberto&&(!document.activeElement||document.activeElement===document.body))texto.focus();return true;
    },
    abrir(){aberto=true;raiz.hidden=false;aoFim();if(e.ativo)texto.focus();lendo();manda({a:'aberta',lado,v:true})},
    fechar(){aberto=false;raiz.hidden=true;grade.hidden=true;lendo();manda({a:'aberta',lado,v:false});if(aoFechar)aoFechar()},
    get aberto(){return aberto},
    get comecou(){return l.length>0}, /* a conversa já tem mensagens */
    religou(){lia=false;lendo();manda({a:'aberta',lado,v:aberto})},
  };
  mostra();tudo();
  return api;
}
