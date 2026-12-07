# 6. O padrão das respostas

O formato que toda resposta de `/v1` tem. Foi combinado em 13/11/2026, depois
dos outros textos desta pasta, e é o que o código segue: está em
`internal/api`. Onde este texto e o [02](02-api-geografica.md) discordam, vale
este.

## O envelope

```json
{"meta": {"next": "20"}, "data": [ ... ]}
```

```json
{"meta": {}, "data": []}
```

```json
{"meta": {"error": {"code": "bad_parameter", "message": "radius: must be a whole number from 1 to 5000", "parameter": "radius"}}, "data": []}
```

- `data` é sempre uma lista, de um tipo só de coisa por endpoint. Vazia quando
  não há o que dar; nunca `null`.
- `meta` é sempre um objeto. A chave só aparece quando tem o que dizer:
  `error` na falha, `next` quando a lista continua.
- O status HTTP diz se deu certo: `200`, `400` (pedido errado), `404` (não
  existe), `422` (pedido certo, sem resposta: não há caminho entre os dois
  pontos), `429` (o visitante pediu demais em pouco tempo; o `code` é
  `too_many_requests` e o cabeçalho `Retry-After` diz em quantos segundos
  perguntar de novo), `500` (falha do servidor), `503` (ainda não: o servidor está
  montando os próprios dados; o `code` é `installing` e o cabeçalho
  `Retry-After` diz em quantos segundos perguntar de novo). Ele chega antes
  do corpo.
- O programa reage ao `code`, que não muda. A `message` é para quem programa.
- Para continuar uma lista, o mesmo pedido com `after=` o valor de `next`. O
  valor não quer dizer nada fora disso.

## Os valores

| Tipo | Como vai | Exemplo |
|---|---|---|
| Texto | string; vazio quando o mapa não sabe | `"name": ""` |
| Identificador | texto, guardado e devolvido como veio | `"id": "n4123456789"` |
| Medida | inteiro, com a unidade no nome da chave | `"meters": 142` |
| Ponto | objeto, em graus com seis casas (11 cm) | `"at": {"lat": -8.06402, "lon": -34.87231}` |
| Linha | lista de pares `[lon, lat]`, a ordem do GeoJSON | `"line": [[-34.9, -8], [-34.894, -8]]` |
| Área | lista de anéis; cada anel é uma linha que termina onde começa: o de fora, depois os buracos | `"area": [[[-34.9, -8], ...]]` |
| Instante | texto, em UTC | `"builtAt": "2026-11-11T18:03:52Z"` |
| Opção | texto de uma lista fechada | `"category": "pharmacy"` |

A linha é o único lugar onde uma posição não é um objeto com nomes: uma rota
tem centenas delas, e nessa ordem o kit de mapa recebe a lista como veio.

Ainda sem uso, reservado para quando houver preço: dinheiro como inteiro em
centavos com a moeda ao lado.

## A coisa separada da medida

Um lugar tem a mesma forma em qualquer endpoint. O que pertence à pergunta
fica ao lado dele:

```json
{"place": {"id": "n3087473845", "name": "Bughin", "category": "pharmacy",
           "at": {"lat": 43.73983, "lon": 7.424074}},
 "meters": 164}
```

Nos itens de `data`, toda chave está sempre presente.

A parada de ônibus vem em `stop` e a linha de ônibus em `transitLine`, do
mesmo jeito:

```json
{"stop": {"id": "n2189614155", "name": "Ostende", "at": {"lat": 43.737443, "lon": 7.424767}}, "meters": 107}
{"transitLine": {"id": "r2207095", "ref": "1", "name": "Monaco-Ville - Saint-Roman", "network": ""}, "direction": "forth"}
```

## Os endpoints

| Endpoint | A pergunta |
|---|---|
| `GET /v1/categories` | Que tipos de lugar posso procurar? |
| `GET /v1/places/nearby` | Que lugares destas categorias ficam a até R metros deste ponto? |
| `POST /v1/places/along` | Que lugares destas categorias ficam a até R metros desta linha? |
| `GET /v1/routes` | Qual o caminho de um ponto ao outro? |
| `POST /v1/corridors` | Que área fica a até R metros desta linha? |
| `GET /v1/streets/search` | Que ruas desta parte do mapa têm um nome parecido com este? |
| `GET /v1/roads/nearby` | Por que ruas um carro pode andar a até R metros deste ponto? |
| `GET /v1/buildings/nearby` | Que construções ficam a até R metros deste ponto? |
| `GET /v1/transit/stops/nearby` | Que paradas ficam a até R metros deste ponto? |
| `GET /v1/transit/lines/nearby` | Que linhas passam a até R metros deste ponto? |
| `GET /v1/transit/lines/path` | Qual o trajeto desta linha? |
| `GET /v1/transit/connections` | Que linhas ligam estes dois pontos, sem trocar de ônibus? |
| `GET /v1/dataset` | De que dados este servidor responde? |
| `GET /v1/metrics/requests` | O que cada endpoint respondeu desde que o servidor subiu? |
| `GET /v1/metrics/day` | O que foi respondido a cada 15 minutos das últimas 24 horas? |
| `GET /v1/metrics/pages` | Quantas vezes cada página do site foi aberta desde que o servidor subiu, e quando foi a última? |
| `GET /v1/metrics/storage` | Quanto espaço os dados ocupam no disco, arquivo por arquivo? |
| `GET /v1/metrics/volume` | Qual o tamanho do disco onde os dados estão, e quanto dele está livre? |
| `GET /v1/metrics/process` | O que o servidor ocupa da máquina agora? |
| `GET /v1/metrics/limits` | Quanto cada visitante pode perguntar, e quantos pedidos foram barrados? |

O `/v1/meta` do [02](02-api-geografica.md) virou `/v1/dataset`: `meta` passou
a ser o nome da metade do envelope. O `/v1/transit/lines/{id}` do 02 virou
`/v1/transit/lines/path?id=r…`, com o parâmetro na query, como os outros; a
resposta são os trechos do trajeto, cada um com `meters` e `line`.

## O pedido com corpo

Pergunta sobre uma linha vai com `POST`, porque a linha não cabe no endereço.
Os parâmetros vão no corpo, num objeto JSON, com os mesmos nomes e as mesmas
regras: número é número, lista é lista, `after` é o texto que veio em `next`.

```json
{"line": [[-34.9, -8], [-34.894, -8]], "radius": 50, "categories": ["fuel", "restaurant"], "limit": 20}
```

Corpo que não é objeto JSON, ou maior que 1 MB: `400`, código `bad_body`.

## O que há na rota

`POST /v1/places/along` devolve os lugares na ordem em que quem percorre a
linha passa por eles:

```json
{"place": {"id": "n1790048569", "name": "", "category": "fuel", "at": {"lat": 43.73198, "lon": 7.417847}},
 "alongMeters": 975, "meters": 17, "side": "left"}
```

- `alongMeters`: quanto da linha vem antes do ponto dela mais próximo do lugar.
- `meters`: do lugar até esse ponto.
- `side`: `left` ou `right`, para quem percorre a linha.

`POST /v1/corridors`, com a mesma `line` e o mesmo `radius`, devolve um item
com `area`: o contorno da área onde a busca olha, para desenhar.

## A busca de rua pelo nome

`GET /v1/streets/search?name=…&south=…&west=…&north=…&east=…`, e `typos`,
`limit` e `after`. A caixa (`south`, `west`, `north`, `east`, em graus) é a
parte do mapa onde procurar: a página que mostra um mapa manda a parte que
está na tela. Cada lado tem no máximo 0,3 grau, uns 33 km.

```json
{"street": {"name": "Rua da Aurora",
            "stretches": [{"meters": 661, "line": [[-34.9, -7.9], [-34.897, -7.9], [-34.894, -7.9]]}]},
 "typos": 1}
```

- `street`: a rua, com o nome como está no mapa e os trechos dela que passam
  pela caixa, emendados. O trecho tem a forma do trecho de uma linha de
  ônibus: `meters` e `line`.
- `typos`: os erros de digitação entre o nome escrito e o nome da rua. Os
  nomes mais próximos vêm primeiro; os empatados, em ordem alfabética.

A busca é para quem digita:

- maiúsculas, acentos e pontuação não contam;
- as palavras podem vir em qualquer ordem, e nem todas as do nome precisam
  ser escritas: `aurora` acha a Rua da Aurora;
- cada palavra escrita pode ter até `typos` erros, de 0 a 2; sem o parâmetro,
  1. Um erro é uma letra a mais, uma a menos, uma trocada, ou duas vizinhas
  invertidas;
- palavra curta aceita menos erro, porque com duas letras trocadas ela já é
  outra palavra: até 2 letras, nenhum; de 3 a 5, um.

Rua é todo caminho com `highway` e `name`. Caminhos com o mesmo nome, escrito
igual, são uma rua só, mesmo quando são duas ruas de mesmo nome em bairros
diferentes: aí elas vêm como trechos do mesmo item.

## As ruas em volta de um ponto

`GET /v1/roads/nearby?lat=…&lon=…`, e `radius` (de 1 a 2000 metros; sem ele,
300), `limit` (de 1 a 1000; sem ele, 20) e `after`. Devolve as ruas por onde
um carro pode andar que passam a até `radius` metros do ponto, da mais
próxima para a mais distante:

```json
{"road": {"id": "w8", "name": "Rua Um", "kind": "residential", "direction": "both",
          "line": [[-34.9, -8], [-34.894, -8]]},
 "meters": 0,
 "nearest": {"lat": -8, "lon": -34.9}}
```

- `road`: a rua, como o mapa a desenha. `kind` é o tipo dela nas palavras do
  OpenStreetMap (`residential`, `primary`, `motorway_link` e os outros que a
  rota conhece). `direction` diz por onde o carro pode ir: `both`, mão dupla;
  `forward`, mão única na ordem dos pontos de `line`; `backward`, mão única
  na ordem contrária. `name` vem vazio quando a rua não tem nome.
- `line`: a rua inteira, também a parte que fica fora do raio. A rua que dá a
  volta (uma rotatória) termina no ponto em que começa.
- `meters` e `nearest`: do ponto pedido até a rua, e o ponto da rua que fica
  a essa distância. Ele está sobre a linha, e nem sempre é um dos pontos
  dela.

É o endpoint de quem quer andar pelas ruas, e não só saber o caminho: a
resposta é a malha em volta do ponto, para ser emendada por quem pediu. Duas
ruas se encontram onde as linhas delas têm um ponto na mesma posição, que
pode ser no meio da linha: a rua não vem cortada nos cruzamentos. Assim ela
tem sempre o mesmo `id` e a mesma `line`, e dois pedidos feitos de pontos
vizinhos trazem as mesmas ruas onde os círculos se sobrepõem. Toda rua que
passa pelo círculo está na resposta, então os cruzamentos dentro dele são
conhecidos por inteiro. Uma lista que continua (`next`) precisa ser pedida
até o fim antes de emendar.

As posições saem com seis casas, 11 cm. Dois pontos do mapa mais próximos
que isso saem iguais, e duas ruas que só passam a essa distância parecem se
encontrar. É raro: no extrato de Mônaco, um par entre 15.677 posições.

## As construções em volta de um ponto

`GET /v1/buildings/nearby?lat=…&lon=…`, e `radius` (de 1 a 1000 metros; sem
ele, 300), `limit` (de 1 a 1000; sem ele, 20) e `after`. Devolve as
construções cujo meio fica a até `radius` metros do ponto, da mais próxima
para a mais distante:

```json
{"building": {"id": "w22", "name": "", "kind": "apartments", "levels": 12, "height": 36.5,
              "at": {"lat": -29.99905, "lon": -50.99995},
              "area": [[[-51, -29.9991], [-50.9999, -29.9991], [-50.99995, -29.999], [-51, -29.9991]]]},
 "meters": 100}
```

- `building`: a construção, como o mapa a desenha. `kind` é o tipo dela nas
  palavras do OpenStreetMap: `yes` na maioria, de que o mapa não diz mais
  nada, e `house`, `apartments`, `school` e muitos outros. `name` vem vazio
  quando ela não tem nome.
- `levels` e `height`: os andares acima do chão e a altura em metros, quando
  o mapa diz. Zero quer dizer que o mapa não diz, e é o caso da maioria.
- `at`: o meio da construção, que é o centro da caixa em volta do contorno.
  É por ele que a construção é achada.
- `area`: o contorno, um anel só, que termina onde começa.
- `meters`: do ponto pedido até `at`.

Construção é todo caminho com `building`, menos `building=no`, e pelo menos
três pontos: casa, prédio, galpão. Ficam de fora as partes de uma construção
(`building:part`) e as que o mapa desenha como relação, com pátio interno ou
em vários pedaços. Como a distância é até o meio, uma construção comprida
pode ter uma parede dentro do círculo e não estar na resposta: quem vai
desenhar uma rua pede um raio um pouco maior do que o que vai desenhar.

É o endpoint de quem quer desenhar o lugar, e não só as ruas dele: o
primeiro a pedir é o jogo de corrida, que põe as construções ao lado da
pista.

## A rota

`GET /v1/routes?from_lat=…&from_lon=…&to_lat=…&to_lon=…`, e `mode`, que hoje
só pode ser `car`. `data` é lista para o dia em que houver alternativas; hoje
vem uma rota:

```json
{"mode": "car", "meters": 994, "seconds": 143,
 "startMeters": 0, "endMeters": 0,
 "steps": [{"name": "Rua Um", "meters": 661}, {"name": "Rua Dois", "meters": 334}],
 "line": [[-34.9, -8], [-34.894, -8], [-34.894, -7.997]]}
```

- `startMeters` e `endMeters`: a que distância da rua está cada ponto pedido.
  A rota começa e termina na rua.
- `seconds`: na velocidade de cada tipo de rua, com as curvas; sem trânsito e
  sem semáforo.
- Sem rota, o status é `422` e o `code` diz o motivo: `no_street_near_from`,
  `no_street_near_to`, `no_route` ou `too_far`.

## O que cada endpoint respondeu

`GET /v1/metrics/requests`, sem parâmetros. Um item para cada endpoint, este
incluído, na ordem da tabela acima, e um último, sem `method` e com `path`
igual a `/v1/`, para os pedidos a endereços que não existem.

```json
{"endpoint": {"method": "GET", "path": "/v1/places/nearby"}, "since": "2026-11-18T15:26:38Z",
 "requests": 1204, "clientErrors": 3, "serverErrors": 0,
 "medianMicroseconds": 51, "p95Microseconds": 139, "maxMicroseconds": 391,
 "bytesSent": 3130400, "bytesReceived": 0}
```

- `endpoint` é a coisa; o resto são as medidas dela, com a unidade no nome.
- `since`: desde quando a contagem vale. É a hora em que o servidor subiu:
  os números ficam na memória e zeram quando ele reinicia.
- `requests`: todos os pedidos, como quer que tenham terminado.
  `clientErrors`: os respondidos com status de 400 a 499, que são o pedido
  errado ou sem resposta possível. `serverErrors`: os de 500 em diante.
- Os tempos, em microssegundos inteiros, vão do momento em que o pedido chega
  ao endpoint até a resposta ser entregue à conexão. A mediana e o percentil
  95 saem de um histograma e podem errar até um oitavo do valor; o máximo é
  exato. Sem pedido, os três são zero.
- `bytesSent` e `bytesReceived` contam o corpo das respostas e dos pedidos,
  sem os cabeçalhos.
- Só totais: nada diz quem pediu, nem o que foi pedido.
- O pedido é contado depois de respondido; por isso o pedido que pergunta não
  aparece na própria resposta.

A página `/observabilidade/` mostra essa resposta em uma tabela e pergunta de
novo a cada dois segundos. Cada linha leva o nome que a consulta tem no site
e, embaixo, o endereço que a responde.

## As últimas 24 horas

`GET /v1/metrics/day`, sem parâmetros. Um item para cada intervalo de 15
minutos do relógio, do mais antigo para o mais novo:

```json
{"from": "2026-12-02T21:30:00Z", "until": "2026-12-02T21:45:00Z", "requests": 7, "clientErrors": 2,
 "serverErrors": 0, "medianMicroseconds": 86, "p95Microseconds": 1769, "maxMicroseconds": 1791,
 "bytesSent": 5319, "bytesReceived": 49}
```

- `from` e `until`: os instantes em que o intervalo começou e em que termina,
  15 minutos depois. Os intervalos começam nos minutos 00, 15, 30 e 45.
- As outras oito chaves são as medidas de `/v1/metrics/requests`, só daquele
  intervalo.
- A lista vai do intervalo em que o servidor subiu até o intervalo em curso,
  que tem o que chegou até agora; num servidor no ar há mais de um dia, são
  os últimos 96 intervalos, que somam 24 horas. O intervalo sem pedido vem
  na lista, com zeros.
- O pedido conta no intervalo em que foi respondido.
- Todos os endpoints entram juntos, e com eles os pedidos a endereços que não
  existem em `/v1`. Os de `/v1/metrics` ficam de fora, este inclusive: a
  página que mostra esses números os lê sem parar e, deixada aberta,
  encheria o dia inteiro com ela mesma.
- Só as últimas 24 horas são guardadas, na memória: 168 KB, com qualquer
  tráfego. Elas voltam a zero quando o servidor reinicia.
- O endereço antigo, `/v1/metrics/minutes`, que dava a última hora minuto a
  minuto, não existe mais.

## As páginas abertas

`GET /v1/metrics/pages`, sem parâmetros. Um item para cada página do site,
na ordem do site: a página inicial, as páginas do painel, o jogo e, por
último, a página de observabilidade.

```json
{"page": "/painel/rota/", "since": "2026-12-02T22:54:24Z", "opened": 2,
 "lastOpened": "2026-12-02T22:54:31Z", "openedByRobots": 0}
```

- `page`: o endereço da página no site.
- `since`: desde quando a contagem vale, que é quando o servidor subiu.
- `opened`: quantas vezes a página foi aberta.
- `lastOpened`: quando foi a última vez, com precisão de um segundo. A
  página que ninguém abriu não tem essa chave.
- `openedByRobots`: quantas vezes foi buscada por programas que percorrem a
  internet e se identificam no nome que mandam. Eles são contados à parte.
- Uma abertura é uma entrega da página a um `GET`. Recarregar conta de novo,
  e as visitas de quem cuida do site contam como as de qualquer pessoa. O
  que a página pede sozinha depois de aberta não conta, nem o `HEAD`, nem o
  endereço sem a barra final, que só leva à página.
- Só os totais são guardados, na memória: nada sobre quem abriu. Eles voltam
  a zero quando o servidor reinicia.
- Não é o arquivo de visitas (`visits.csv`), que guarda os dias, as marcas e
  os visitantes e só é mostrado a quem tem a chave. Estes números são
  públicos e são contados mesmo com `-no-visits`.

## O espaço em disco

`GET /v1/metrics/storage`, sem parâmetros. Um item para cada arquivo da pasta
de dados que o servidor conhece pelo nome.

```json
{"file": "nodes.coord", "kind": "store", "bytes": 1440944}
```

- `file`: o nome do arquivo. `bytes`: o comprimento dele.
- `kind`, de uma lista fechada: `store` (os arquivos dos nós, das vias e das
  relações, feitos do extrato), `index` (os `near.*`, onde as buscas
  procuram), `map` (um `.pmtiles`, os tiles do mapa), `extract` (um
  `.osm.pbf`, de onde tudo veio) e `other`.
- A ordem é a dos tipos acima e, dentro de cada um, a dos nomes.
- O que mais houver na pasta, ou em pastas dentro dela, vem somado em um
  último item, com `kind` igual a `other` e `file` vazio: o nome de um
  arquivo que o servidor não conhece não é da conta de ninguém.
- Os tamanhos são lidos do disco a cada pedido. Nenhum arquivo é aberto.

A página `/observabilidade/` mostra a lista, com a parte que cada arquivo é
do total, e pergunta de novo a cada meio minuto.

## O disco onde os dados estão

`GET /v1/metrics/volume`, sem parâmetros. Um item:

```json
{"bytes": 270553174016, "bytesFree": 24043057152}
```

- `bytes`: o tamanho do volume onde a pasta de dados está.
- `bytesFree`: quanto dele um programa ainda pode gravar. É o "disponível" do
  `df`: a reserva do administrador não entra.
- Em Linux, macOS e FreeBSD. Em outro sistema a lista vem vazia.

## O programa

`GET /v1/metrics/process`, sem parâmetros. Um item:

```json
{"since": "2026-11-18T18:12:47Z", "goroutines": 5, "processors": 2,
 "heapBytes": 1213440, "systemBytes": 8273920}
```

- `since`: quando o programa subiu.
- `goroutines`: quantas existem agora. `processors`: quantos processadores
  podem rodar o programa ao mesmo tempo.
- `heapBytes`: o espaço dos objetos do programa, os em uso e os que o coletor
  ainda não recolheu.
- `systemBytes`: tudo o que o programa recebeu do sistema e não devolveu.
- Os arquivos de dados não entram em nenhum dos dois: são lidos mapeados na
  memória, e as páginas deles ficam no cache do sistema, que as retoma
  quando precisa. Por isso um servidor sobre gigabytes de dados mostra aqui
  poucos megabytes.

## O limite de uso

Cada visitante tem uma conta de pedidos. Pode gastar tudo de uma vez, e ela é
devolvida aos poucos, por igual, minuto a minuto. O pedido além da conta é
respondido na hora, sem chegar ao endpoint:

```
HTTP/1.1 429 Too Many Requests
Retry-After: 1

{"meta": {"error": {"code": "too_many_requests", "message": "too many requests from this address in a short time: 40 may be made at once and 240 more every minute; ask again in 1 s"}}, "data": []}
```

- O envelope é o de sempre: o cliente lê com a estrutura que já tem.
- `Retry-After` vem em segundos inteiros, arredondados para cima. Perguntar
  de novo depois deles nunca é cedo demais.
- O visitante é o endereço de onde o pedido vem; no IPv6, a rede /64.
- O limite vale para o que é perguntado em `/v1`. As perguntas sobre o
  servidor (`/v1/metrics/...`) têm conta separada. Páginas, arquivos e mapa
  não têm limite.
- O pedido barrado não entra em `/v1/metrics/requests` nem em
  `/v1/metrics/day`.

`GET /v1/metrics/limits`, sem parâmetros. Um item para cada limite:

```json
{"limit": {"questions": "map", "atOnce": 40, "perMinute": 240},
 "since": "2026-11-23T16:48:44Z", "refused": 60}
```

- `limit.questions`: uma de uma lista fechada. `map`, as perguntas ao mapa;
  `server`, as perguntas sobre o servidor.
- `limit.atOnce`: quantos pedidos o visitante pode fazer de uma vez, depois
  de um tempo sem pedir. `limit.perMinute`: quantos são devolvidos por
  minuto, até `atOnce`.
- `since`: desde quando a conta é feita. `refused`: quantos pedidos
  receberam `429` desde então.
- Só o total: não diz quem foi barrado, nem quantos visitantes houve.
- Servidor iniciado sem limite: `data` vem vazio.

## A instalação, enquanto acontece

Este endpoint existe só enquanto a pasta de dados é montada, antes de haver
site. Quem responde é quem está montando: o próprio servidor, quando sobe
com a pasta incompleta, ou o instalador à parte (`geosetup -addr`). A forma
é a mesma. Quando a instalação termina o endpoint deixa de existir.

Enquanto o servidor se instala, todas as outras perguntas em `/v1` recebem
`503` com `code` igual a `installing`. As páginas do site aparecem nos seus
endereços, sem seus scripts, debaixo de uma janela que não se fecha e mostra
a instalação; elas não perguntam nada a `/v1`. Quem pergunta é a página da
instalação, que a janela mostra e que fica em `/instalacao/`.

`GET /v1/setup/steps`, sem parâmetros. Um item por passo, na ordem em que são
feitos:

```json
{"step": "extract", "state": "running", "started": "2026-11-18T18:45:50Z",
 "finished": "", "bytesDone": 417216, "bytesTotal": 1759101}
```

- `step`: um de `extract` (baixar o extrato), `stores` (gravar os arquivos),
  `index` (montar o índice) e `map` (recortar o mapa). Com `-no-map` o mapa
  não é um passo, e a lista tem três.
- `state`: um de `waiting`, `running`, `done`, `skipped` e `failed`.
  `skipped` é o passo que não tinha o que fazer: o resultado já estava na
  pasta, ou não era preciso. Quando a instalação para com erro, o passo
  `failed` é o que estava sendo feito ou, se nenhum estava, o seguinte.
- `started` e `finished`: instantes; vazios enquanto o passo não começa e
  não termina, e no passo pulado.
- `bytesDone` e `bytesTotal`: quanto do extrato já chegou (no download) ou
  já foi lido (na importação), e quanto ele tem. Zero nos dois passos que
  não têm tamanho a dizer, o índice e o mapa.
- O motivo de um erro não vem na resposta: ele cita arquivos e pastas da
  máquina, e o endereço pode estar aberto para a rede. Fica no terminal.

A página da instalação lê esse endpoint a cada segundo. Quando a instalação
termina, o endpoint deixa de responder; a página então pergunta por
`/v1/dataset`, que só o site tem, e quando ele responde o site está no ar: a
janela some e a página que estava debaixo dela é carregada de novo, agora
inteira. Com o instalador à parte, que larga o endereço quando termina, a
página passa para o site quando o servidor sobe.

## O que pode mudar

- A qualquer hora: endpoint novo, chave nova, opção nova numa lista fechada,
  código de erro novo. O cliente deixa passar o que não conhece.
- Nunca dentro de `/v1`: tirar uma chave, ou trocar nome, tipo, unidade ou
  sentido.

## O que o servidor recusa

- Parâmetro que o endpoint não tem (`raduis=500`). Aceitar seria responder com
  o valor padrão, como se nada estivesse errado.
- Endereço que não dá para ler inteiro, como o que usa ponto e vírgula onde ia
  vírgula. O código do erro é `bad_query`.

## O que mudou em relação ao 02

| No 02 | Agora |
|---|---|
| lista com nome próprio (`places`) e `truncated` | `data`, e `meta.next` |
| sem paginação | `limit` e `after` |
| `lat` e `lon` soltos no lugar | o ponto é um objeto, em `at` |
| `meters` dentro do lugar | `meters` ao lado do lugar |
| erro `{"error": {...}}` | o mesmo conteúdo, dentro de `meta` |
| identificador `osm-n-123` | `n123` (ponto) e `w123` (construção) |
| `Server-Timing` como ideia | feito: o tempo do servidor vai no cabeçalho |

## O que ficou de fora

- **Compressão.** As respostas ainda saem sem gzip.
- **Inteiro no lugar de grau decimal.** Só compensa para microcontrolador; os
  kits de mapa de telefone recebem decimal direto.
- **Limite de pedidos por cliente.**
