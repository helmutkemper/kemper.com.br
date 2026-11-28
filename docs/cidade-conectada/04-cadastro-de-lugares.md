# 4. O cadastro de lugares

A pergunta que abriu este texto: abri uma padaria. Como o Google garante que
eu sou o dono? Como ele sabe que o cadastro é verdade?

## A resposta curta

Ele não garante. O Google não confere propriedade: confere que quem pede o
cadastro **controla** o lugar, o telefone ou o endereço. E não trata o
cadastro como verdade conferida uma vez; trata como algo a vigiar para sempre,
com outras fontes, denúncias e modelos que procuram fraude. Mesmo assim,
remove milhões de perfis falsos por ano.

Uma prefeitura parte de outra posição. Ela sabe quem a pessoa é e tem o
registro do negócio. É aqui que o produto pode ser melhor que o mapa gratuito.

## Como o Google faz

### 1. O pedido

O dono cria o perfil da empresa, ou reivindica um perfil que já existe no
mapa, com uma conta Google. O perfil só passa a ser administrado por ele
depois da verificação.

### 2. A verificação

Quem escolhe o método é o Google, e a escolha não pode ser trocada. As opções
dependem do tipo de negócio, do que já é público sobre ele, da região e do
horário. Às vezes ele exige mais de um método.

| Método | O que prova |
|---|---|
| Código por ligação ou SMS para o telefone do negócio | que a pessoa atende aquele telefone |
| Código por e-mail | que a pessoa lê aquele e-mail |
| Cartão postal com um código de 5 dígitos, enviado pelo correio | que a pessoa recebe correspondência naquele endereço |
| Vídeo gravado no local | ver abaixo |
| Chamada de vídeo ao vivo com um atendente | o mesmo do vídeo, com alguém fazendo perguntas |
| Site já verificado no Search Console | que a pessoa controla o site do negócio; pode liberar na hora |
| Verificação em lote, para quem tem 10 ou mais unidades | a rede, de uma vez |

O vídeo é hoje o método que mais aparece para perfis novos, segundo quem
trabalha com isso; o postal ficou raro. O vídeo precisa ser contínuo, sem
cortes, com pelo menos 30 segundos, gravado e enviado pelo celular de dentro
do próprio perfil. Ele tem de mostrar três coisas:

1. **O lugar.** Placa da rua, número do prédio, os vizinhos: prova de que a
   gravação é no endereço do mapa.
2. **O negócio.** A fachada ou a placa com o nome igual ao do perfil.
3. **A gestão.** Algo que só quem trabalha ali alcança: abrir o caixa, usar a
   máquina de cartão, entrar na cozinha ou no estoque, abrir a porta com a
   chave.

Depois de enviado, o pedido passa por revisão, que leva até 5 dias úteis.

Repare no que o terceiro item prova. O gerente que tem a chave passa nele. O
texto de ajuda do próprio Google fala em confirmar que a pessoa administra ou
representa o negócio, e não que é a proprietária. Contrato social, alvará e
CNPJ não são exigidos no caminho normal: um documento pode aparecer no vídeo
como reforço, e o suporte pode pedir um quando a verificação falha.

### 3. De onde vem o resto da informação

O perfil não é só o que o dono escreveu. O Google diz que monta os perfis com
quatro fontes: o que é público na internet (o site do negócio, por exemplo),
dados licenciados de terceiros, usuários (entre eles o dono) e as próprias
interações do Google com o lugar. Ele pode alterar um perfil a partir de
relatos de usuários e de dado licenciado, e o dono pode rever essas alterações
no próprio perfil.

No Brasil há um exemplo de fonte oficial: o Ministério da Saúde e o Google
fizeram uma parceria para levar ao Google Maps a localização e o horário dos
estabelecimentos do CNES, o cadastro nacional de saúde.

### 4. A vigilância

- Mudar dados importantes do negócio, como o endereço, pode exigir uma nova
  verificação.
- Qualquer pessoa pode sugerir uma correção ou denunciar um perfil.
- Modelos procuram edições estranhas. O exemplo do Google: trocar "Zoe's
  Coffee House" por "Zoe's Cafe" é normal; passar de café a encanador de um
  dia para o outro é sinal de fraude.
- Donos verificados e ativos passaram a receber um e-mail para revisar edições
  importantes antes que elas entrem no ar.

Os números de 2025 que o Google publicou: mais de 13 milhões de perfis de
empresa falsos removidos e 79 milhões de edições imprecisas ou não verificadas
bloqueadas.

### O que isso ensina

- Verificar é juntar indícios de controle, e não achar uma prova definitiva.
- A verificação tem prazo de validade: o que muda precisa ser conferido de
  novo.
- O cadastro precisa de mais de uma fonte por lugar, e de saber qual fonte
  disse o quê.
- Sem vigilância depois, a verificação da entrada não segura a qualidade.

## O que a prefeitura tem e o Google não tem

| | Google | Prefeitura |
|---|---|---|
| Quem é a pessoa | uma conta de e-mail | o CPF, pelo login gov.br, com o nível de confiança da conta |
| Quem responde pelo negócio | não sabe; infere pelo controle do lugar | o cadastro mercantil do município e o CNPJ dizem |
| Se o negócio pode funcionar ali | não sabe | foi ela que deu o alvará |
| Conferir no local | pede um vídeo | tem fiscais |
| Quando o negócio fecha | descobre por denúncia | a baixa do CNPJ e do alvará avisam |

A consequência é uma inversão. O Google precisa descobrir o lugar e depois
achar o dono. A prefeitura pode fazer o lugar **nascer do registro**: quando
a padaria recebe o alvará, ela entra no mapa da cidade com nome, atividade e
endereço. O dono só confirma e completa.

## O modelo proposto

### Cada lugar tem um nível, e cada campo tem uma fonte

| Nível | Quer dizer | Exemplo |
|---|---|---|
| `government` | o lugar é do governo e quem mantém é a secretaria responsável | unidade de saúde, escola municipal |
| `licensed` | há um negócio licenciado neste endereço, segundo o registro | a padaria com alvará, antes de o dono aparecer |
| `owner` | uma pessoa ligada ao CNPJ confirmou os dados | a padaria depois que o dono entrou |
| `none` | veio do mapa colaborativo; ninguém conferiu | o que está só no OpenStreetMap |

Cada campo guarda de onde veio e quando: o endereço veio do registro em tal
dia, o horário veio do dono em outro. É o que permite mostrar ao morador
"horário informado pelo responsável em março" e, ao servidor, o que está
velho.

### O caminho da padaria

1. O dono entra com a conta gov.br. O sistema recebe o CPF e o nível da conta
   e exige prata ou ouro.
2. Ele informa o CNPJ, ou escolhe a padaria no mapa.
3. O sistema confere, sem perguntar nada a ninguém:
   - o CNPJ está ativo;
   - a atividade registrada combina com a categoria;
   - o endereço do estabelecimento cai no lugar marcado;
   - o CPF de quem entrou é de um sócio, do administrador ou do responsável
     pelo CNPJ.
4. Tudo confere: o lugar passa a `owner` na hora, e o dono edita horário,
   telefone e fotos.
5. Algo não confere (quem entrou é o gerente, por exemplo): o pedido vai para
   um de dois caminhos. O responsável pelo CNPJ entra e autoriza aquela
   pessoa; ou o pedido cai na fila de um servidor, com o documento anexado.
6. Mudar nome, categoria ou posição reabre a conferência. Mudar horário e
   telefone não.

O passo 3 é o que o Google não consegue fazer. A última conferência dele
depende de onde vêm os dados: do cadastro mercantil do próprio município ou,
onde o ente tiver acesso, da consulta de CNPJ que a Receita oferece a órgãos
públicos ([05](05-dados.md)).

### Quem não tem CNPJ

Feirante, ambulante, barraca de praia. Se a prefeitura dá a licença, a licença
faz o papel do CNPJ. Se não dá, o lugar fica em `none`, e o mapa diz isso.

### Manter verdadeiro

- **Prazo.** Cadastro confirmado mostra a data. Passado um ano, o sistema pede
  ao dono que confirme de novo; sem resposta, o selo perde a data, e não o
  lugar.
- **Denúncia.** "Este lugar fechou", "o horário está errado". Vai para o dono,
  se houver, e para a fila do servidor. Uma denúncia sozinha não muda nada.
- **Registro.** CNPJ baixado ou alvará cancelado marca o lugar como fechado
  sem esperar ninguém.
- **Histórico.** Toda mudança guarda quem fez, quando e com que nível.

### Abusos a prever

| O abuso | A defesa |
|---|---|
| Alguém reivindica o negócio de outro | o CPF tem de estar no registro do CNPJ |
| O ex-sócio continua editando | a conferência é refeita a cada entrada, contra o registro atual |
| O concorrente denuncia que fechou | denúncia não fecha lugar; quem fecha é o registro, o dono ou o servidor |
| O dono muda a categoria para aparecer em outra busca | categoria tem de combinar com a atividade registrada |

### Dados pessoais

O CPF nunca aparece. O morador vê "conferido pela prefeitura em tal data", e
mais nada. O sistema guarda o mínimo: o vínculo entre a pessoa e o lugar, e o
histórico.

## O que dá para mostrar na demonstração

- **Login gov.br de verdade, não.** A integração é pedida por um agente
  público, o município precisa ter aderido à Rede GOV.BR, e o sistema tem de
  estar num domínio oficial de governo. Um site pessoal não se qualifica. A
  demonstração usa um login simulado, com o aviso escrito na tela.
- **O fluxo inteiro, sim,** com negócios inventados em ruas de verdade, como
  nos apartamentos da demonstração "Onde morar".
- **CNPJ de verdade, com cuidado.** Os dados abertos do CNPJ trazem endereço,
  atividade e situação de cada estabelecimento, e são públicos. O CPF dos
  sócios vem mascarado, então a conferência do passo 3 não pode ser real. E há
  um problema de bom senso: pelo que sei, a base inclui microempreendedores
  individuais, e o endereço de muitos deles é a casa da pessoa. Um site
  pessoal não deve pôr isso num mapa. Se a demonstração usar CNPJ real, que
  seja só de categorias com porta para a rua, ou só a contagem por bairro.

## Os endpoints deste módulo

Só um esboço, para mostrar que a escrita fica separada da leitura. O desenho
fica para quando o módulo for a vez.

| Endpoint | O que faz |
|---|---|
| `POST /v1/places/{id}/claims` | abre o pedido de quem diz responder pelo lugar |
| `GET /v1/claims/{id}` | diz em que pé está o pedido |
| `PATCH /v1/places/{id}` | o responsável ou o servidor corrige um campo |
| `POST /v1/places/{id}/reports` | o morador avisa que algo está errado |
| `GET /v1/places/{id}/history` | o servidor vê quem mudou o quê |

## Fontes

Lidas em 13/11/2026.

- Google, verificar a empresa (métodos, prazos): <https://support.google.com/business/answer/7107242?hl=en>
- Google, verificação por vídeo (o que o vídeo tem de mostrar): <https://support.google.com/business/answer/14271705?hl=en>
- Google, de onde vem a informação dos perfis: <https://support.google.com/business/answer/2721884?hl=en>
- Google, atualizações feitas por ele no perfil: <https://support.google.com/business/answer/3480441?hl=en-GB>
- Google, números de 2025 e o e-mail de revisão para os donos: <https://blog.google/products-and-platforms/products/maps/new-ways-were-protecting-businesses-on-maps/>
- Google, o modelo que procura edições suspeitas: <https://blog.google/products-and-platforms/products/maps/google-business-profiles-ai-fake-reviews/>
- Vídeo como método mais comum, postal raro (BrightLocal; wearetg.com): <https://www.brightlocal.com/learn/verifying-google-business-profile/>, <https://www.wearetg.com/?p=16119>
- Documentos não exigidos no vídeo (comunidade de ajuda do Google): <https://support.google.com/business/community-guide/342311022/how-to-verify-your-google-business-profile-everything-you-need-to-know-about-google-verification?hl=en>
- Documento pedido pelo suporte quando a verificação falha (comunidade de ajuda do Google): <https://support.google.com/business/community-guide/241023170/no-other-verification-methods-available?hl=en-GB>
- CNES no Google Maps (Conasems): <https://portal.conasems.org.br/orientacoes-tecnicas/noticias/6308_localizacao-e-horario-de-funcionamento-de-estabelecimentos-de-saude-registrados-no-cnes-serao-disponibilizados-via-google-mapas>
- Integração ao login gov.br (quem pode pedir): <https://www.gov.br/governodigital/pt-br/estrategias-e-governanca-digital/transformacao-digital/servico-de-integracao-aos-produtos-de-identidade-digital-gov.br>
- Exigência de domínio oficial de governo (manual do e-SUS APS, citando a Portaria SGD/MGI 7.076/2024): <http://sisaps.saude.gov.br/sistemas/esusaps/docs/manual/APOIO/Login_GOV.BR/>
- Níveis da conta gov.br (UFPB): <https://conhecimento.sti.ufpb.br/index.php/books/assinatura-digital-govbr/page/tipos-de-conta/export/pdf>
- Dados abertos do CNPJ, CPF mascarado (Atlas Público): <https://atlaspublico.com.br/guias/socios-de-uma-empresa-e-outras-empresas>

Não conferido: como é o cadastro mercantil do Recife por dentro, e se o
município teria acesso à consulta de CNPJ com o CPF dos sócios. As duas coisas
se descobrem numa conversa com a Emprel ou com a secretaria de finanças.
