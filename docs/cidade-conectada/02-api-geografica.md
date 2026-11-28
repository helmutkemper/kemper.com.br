# 2. A API geográfica

Os endpoints da parte geográfica, um por pergunta. Nada aqui tem código
ainda, a não ser onde a coluna "hoje" diz que existe.

Os nomes, números e identificadores dos exemplos são inventados.

O formato das respostas foi combinado de outro jeito depois deste texto: vale
o [06](06-padrao-json.md). A lista de endpoints e as perguntas continuam as
mesmas; os exemplos abaixo mostram os campos como eram antes.

## As regras da casa

1. **Um endpoint, uma pergunta.** O teste: descrever o endpoint numa frase
   sem usar "e". "Qual o caminho de A a B" passa. "Qual o caminho de A a B e o
   que há perto das pontas" não passa.
2. **Quem junta é o cliente.** A página que precisa de rota, farmácias e
   paradas faz três chamadas em paralelo. O servidor nunca monta uma resposta
   com dois assuntos.
3. **Leitura é `GET`.** `POST` só quando a entrada é uma geometria grande
   demais para caber num endereço (uma linha, uma lista de pontos).
4. **As mesmas formas em todo lugar.** Um lugar é sempre o mesmo objeto.
   Distância é sempre em metros, tempo em segundos, e os nomes dos campos
   dizem a unidade (`meters`, `seconds`).
5. **Latitude e longitude sempre com nome.** Em parâmetros e em objetos:
   `lat` e `lon`, nunca um par solto, porque par solto é onde se troca a
   ordem. A exceção são as geometrias GeoJSON, que seguem a ordem do padrão:
   `[lon, lat]`.
6. **Lista fechada de categorias.** O cliente escolhe entre categorias que a
   API publica. Não há filtro livre nem tag do OpenStreetMap na resposta: quem
   usa a API não precisa conhecer o vocabulário do OSM, e a fonte de uma
   categoria pode mudar sem quebrar ninguém.
7. **Limites no contrato.** Raio máximo, tamanho máximo de linha, máximo de
   resultados: tudo publicado em `/v1/meta` e repetido na mensagem de erro.
8. **Um formato de erro.**

   ```json
   {"error": {"code": "radius_too_large", "message": "radius: at most 5000", "parameter": "radius"}}
   ```

   `400` para parâmetro ausente ou inválido. `404` para identificador que não
   existe. `422` para pedido bem formado que não tem resposta (`no_route`,
   `no_street`, `too_far`). O `code` é para programas; a página traduz o
   `code`, e não a `message`.
9. **Versão no caminho.** `/v1`. Campo novo não muda a versão; campo removido
   ou com outro sentido muda.
10. **Toda lista vem dentro de um objeto** e diz se foi cortada
    (`"truncated": true`). Não há paginação na primeira versão: quem quer
    menos resultados aperta o raio ou a categoria.

## O mapa dos endpoints

| Grupo | Endpoint | A pergunta | Hoje | Fase |
|---|---|---|---|---|
| Lugares | `GET /v1/categories` | Que tipos de lugar posso procurar? | não existe | 2 |
| | `GET /v1/places/nearby` | O que há a até R metros deste ponto? | só caixas e bancos, dentro de `/api/answer` | 1 e 2 |
| | `POST /v1/places/along` | O que há a até D metros desta linha? | não existe | 3 |
| | `GET /v1/places/inside` | O que há dentro deste retângulo do mapa? | não existe | 2 |
| | `GET /v1/places/search` | Que lugares têm este nome? | não existe | 4 |
| | `GET /v1/places/{id}` | O que se sabe sobre este lugar? | não existe | 2 |
| Endereços | `GET /v1/addresses/search` | Onde fica este endereço? | não existe | 5 |
| | `GET /v1/addresses/reverse` | Que endereço é este ponto? | não existe | 5 |
| Rotas | `GET /v1/routes` | Qual o caminho de A a B? | de carro, dentro de `/api/answer` | 1 |
| | `POST /v1/travel-times` | Quanto tempo daqui até cada um destes pontos? | não existe | 6 |
| | `GET /v1/reach` | Até onde se chega em T minutos saindo daqui? | não existe | 6 |
| Transporte | `GET /v1/transit/stops/nearby` | Que paradas há a até R metros? | dentro de `/api/answer` | 1 |
| | `GET /v1/transit/lines/nearby` | Que linhas passam a até R metros? | dentro de `/api/answer` | 1 |
| | `GET /v1/transit/connections` | Que linhas ligam A a B sem baldeação? | dentro de `/api/answer` | 1 |
| | `GET /v1/transit/lines/search` | Que linha tem este número ou nome? | não existe | 6 |
| | `GET /v1/transit/lines/{id}` | Qual o trajeto desta linha? | não existe | 6 |
| Território | `GET /v1/areas/at` | Em que bairro e município está este ponto? | não existe | 5 |
| | `GET /v1/areas` | Que áreas deste tipo existem? | não existe | 5 |
| | `GET /v1/areas/{id}` | Qual o contorno desta área? | não existe | 5 |
| Serviço | `GET /v1/meta` | De que dados é este serviço, e quais os limites? | `/api/facts`, sem os limites | 1 |
| | `GET /healthz` | O serviço está de pé? | não existe | 1 |
| Desenho | `GET /style.json`, `GET /tiles/{versão}/map.pmtiles` | Como desenhar o mapa? | existem | |

As quatro funções pedidas ficam assim: rotas em `/v1/routes`; pontos de
interesse ao longo da rota em `/v1/places/along`; proximidade em
`/v1/places/nearby`; procura por nome em `/v1/places/search`, com a ajuda de
`/v1/categories` (ver "O caso do posto de saúde").

## Formas comuns

Um lugar, como aparece em qualquer lista:

```json
{
  "id": "osm-n-4123456789",
  "name": "Farmácia do Cais",
  "category": "pharmacy",
  "lat": -8.06402,
  "lon": -34.87231
}
```

Cada lista acrescenta ao lugar a medida da pergunta que foi feita: `meters` na
proximidade, `along`, `offset` e `side` na linha. O resto (endereço, telefone,
horário, fonte, verificação) só vem em `/v1/places/{id}`.

O `id` é um texto opaco. O prefixo diz a fonte (`osm-`, `cnes-`, `city-`),
mas o cliente não deve desmontá-lo. Identificadores do OSM mudam quando um
voluntário apaga e recria um objeto; o cadastro de lugares
([04](04-cadastro-de-lugares.md)) dá identificador próprio ao que for oficial.

## Lugares

### `GET /v1/categories`

Que tipos de lugar posso procurar?

| Parâmetro | | |
|---|---|---|
| `q` | opcional | texto digitado; devolve só as categorias que casam com ele |

```json
{
  "categories": [
    {"id": "pharmacy", "label": "Farmácia", "group": "health"},
    {"id": "health_center", "label": "Posto de saúde", "group": "health"}
  ]
}
```

Primeira lista, com a regra do OpenStreetMap para as que não deixam dúvida:

| `id` | Rótulo | Regra no OSM |
|---|---|---|
| `atm` | Caixa eletrônico | `amenity=atm` (já existe no código) |
| `bank` | Banco | `amenity=bank` (já existe no código) |
| `pharmacy` | Farmácia | `amenity=pharmacy` |
| `hospital` | Hospital | `amenity=hospital` |
| `health_center` | Posto de saúde | a decidir olhando a base: os postos aparecem com mais de uma marcação |
| `fuel` | Posto de combustível | `amenity=fuel` |
| `restaurant` | Restaurante | `amenity=restaurant` |
| `bakery` | Padaria | `shop=bakery` |
| `supermarket` | Supermercado | `shop=supermarket` |
| `lottery` | Lotérica | `shop=lottery` |
| `school` | Escola | `amenity=school` |
| `police` | Delegacia e posto policial | `amenity=police` |
| `post_office` | Correios | `amenity=post_office` |
| `parking` | Estacionamento | `amenity=parking` |

As regras ficam num lugar só, como hoje ficam as de caixa e de parada:
`internal/geo/features`. Parada de ônibus não entra nesta lista; parada é
assunto dos endpoints de transporte, para não haver dois caminhos para a
mesma coisa.

### `GET /v1/places/nearby`

O que há a até R metros deste ponto?

| Parâmetro | | |
|---|---|---|
| `lat`, `lon` | obrigatórios | o ponto |
| `categories` | obrigatório | de 1 a 10 categorias, separadas por vírgula |
| `radius` | opcional | metros; padrão 300, máximo 5000 |
| `limit` | opcional | padrão 20, máximo 100 |

```
GET /v1/places/nearby?lat=-8.0631&lon=-34.8711&radius=300&categories=pharmacy
```

```json
{
  "center": {"lat": -8.0631, "lon": -34.8711},
  "radius": 300,
  "places": [
    {"id": "osm-n-4123456789", "name": "Farmácia do Cais", "category": "pharmacy",
     "lat": -8.06402, "lon": -34.87231, "meters": 142}
  ],
  "truncated": false
}
```

Ordenado por `meters`, que é distância em linha reta. Em Recife isso engana:
300 m em linha reta podem estar do outro lado do Capibaribe. A distância
andando é outra pergunta, e tem endpoint próprio: a página pede os lugares
aqui e depois pede os tempos em `/v1/travel-times`.

### `POST /v1/places/along`

O que há a até D metros desta linha?

O desenho completo, com a geometria e as decisões, está em
[03](03-lugares-ao-longo-da-rota.md). O contrato:

```json
{
  "line": {"type": "LineString", "coordinates": [[-34.8711, -8.0631], [-34.8719, -8.0633]]},
  "distance": 50,
  "categories": ["fuel", "restaurant"],
  "limit": 50
}
```

```json
{
  "distance": 50,
  "lineMeters": 8140,
  "places": [
    {"id": "osm-w-298765432", "name": "Posto Aurora", "category": "fuel",
     "lat": -8.07155, "lon": -34.88012,
     "along": 1240, "offset": 23, "side": "right"}
  ],
  "truncated": false
}
```

`along` são os metros desde o começo da linha até o ponto dela mais próximo do
lugar. `offset` são os metros entre o lugar e a linha. `side` diz de que lado
fica para quem percorre a linha. Ordenado por `along`.

O endpoint recebe uma linha, e não os pontos A e B. Ele não sabe o que é uma
rota. A página pede a rota em `/v1/routes` e devolve a `geometry` que recebeu.

### `GET /v1/places/inside`

O que há dentro deste retângulo do mapa? É o que a página chama quando o
usuário arrasta o mapa com uma categoria ligada.

| Parâmetro | | |
|---|---|---|
| `south`, `west`, `north`, `east` | obrigatórios | os lados do retângulo, em graus |
| `categories` | obrigatório | de 1 a 10 |
| `limit` | opcional | padrão 200, máximo 1000 |

A área do retângulo tem teto, para que ninguém peça o estado inteiro.

### `GET /v1/places/search`

Que lugares têm este nome?

| Parâmetro | | |
|---|---|---|
| `q` | obrigatório | o texto; no mínimo 2 letras |
| `lat`, `lon` | opcionais | de onde a pessoa procura; desempata pelo mais perto e preenche `meters` |
| `categories` | opcional | restringe a busca |
| `limit` | opcional | padrão 10, máximo 50 |

A busca vale dentro da área servida (a cidade e uma margem), que `/v1/meta`
informa. Sem isso, "padaria" devolveria o Brasil.

Como casa o texto, na primeira versão: sem maiúsculas e sem acentos (o
`internal/geo/textfold` já faz isso), palavra por palavra, pelo começo de cada
palavra. "farm cais" acha "Farmácia do Cais". A ordem do resultado é: nome
igual, depois nome que começa com o texto, depois os outros, e o mais perto
primeiro em cada grupo. Tolerância a erro de digitação fica para depois.

#### O caso do posto de saúde

"Posto de saúde" não é um nome, é um tipo. Os postos costumam se chamar "USF
Fulano de Tal" ou "Policlínica Tal"; a busca por nome acharia poucos. O mesmo
vale para "caixa eletrônico" e "farmácia".

Por isso a caixa de busca da página faz duas chamadas em paralelo:

- `GET /v1/categories?q=posto de saude` devolve a categoria `health_center`, e
  a página oferece "Postos de saúde perto de você", que é uma chamada a
  `/v1/places/nearby`;
- `GET /v1/places/search?q=posto de saude` devolve os lugares que têm essas
  palavras no nome.

Cada endpoint continua com uma pergunta só. Quem decide o que mostrar primeiro
é a página.

### `GET /v1/places/{id}`

O que se sabe sobre este lugar?

```json
{
  "id": "osm-n-4123456789",
  "name": "Farmácia do Cais",
  "category": "pharmacy",
  "lat": -8.06402,
  "lon": -34.87231,
  "address": {"street": "Rua do Cais", "number": "125", "neighborhood": "Recife", "city": "Recife", "state": "PE"},
  "phone": "+55 81 0000-0000",
  "openingHours": "Mo-Sa 07:00-22:00",
  "source": {"name": "OpenStreetMap", "updated": "2026-11-09"},
  "verification": {"level": "none"}
}
```

Campo que a fonte não tem não aparece. `verification` é explicado em
[04](04-cadastro-de-lugares.md).

## Endereços

> **Uma parte foi feita em 15/11/2026,** com outro nome: `GET
> /v1/streets/search` acha ruas pelo nome, mesmo com erros de digitação,
> dentro da parte do mapa que a página mostra. Não tem número de imóvel nem
> bairro, e não procura na cidade inteira: o que este texto descreve abaixo
> continua por fazer. O formato está no [06](06-padrao-json.md), e o passo a
> passo da busca no README da raiz, em "Streets by name".

### `GET /v1/addresses/search`

Onde fica este endereço? Recebe `q` ("rua da aurora 500") e, opcionalmente,
`lat` e `lon` para desempatar.

```json
{
  "addresses": [
    {"label": "Rua da Aurora, 500 - Boa Vista, Recife", "lat": -8.0578, "lon": -34.8815, "precision": "number"}
  ]
}
```

`precision` é a parte que importa: `number` quando o número do imóvel é
conhecido, `street` quando só a rua foi achada, `area` quando só o bairro. A
API nunca finge um número que não tem. De onde vêm os números está em
[05](05-dados.md).

### `GET /v1/addresses/reverse`

Que endereço é este ponto? Recebe `lat` e `lon`; devolve a rua com nome mais
próxima, a distância até ela, o bairro e o município. É o que qualquer
formulário de "marque no mapa onde é o problema" precisa.

## Rotas

### `GET /v1/routes`

Qual o caminho de A a B? Só isso: sem lugares, sem linhas de ônibus, sem
vizinhança das pontas.

| Parâmetro | | |
|---|---|---|
| `from_lat`, `from_lon` | obrigatórios | a origem |
| `to_lat`, `to_lon` | obrigatórios | o destino |
| `mode` | opcional | `car` (padrão, o que existe); depois `foot` e `bicycle` |

```
GET /v1/routes?from_lat=-8.0631&from_lon=-34.8711&to_lat=-8.1190&to_lon=-34.9040
```

```json
{
  "mode": "car",
  "meters": 8140,
  "seconds": 912,
  "from": {"lat": -8.06312, "lon": -34.87105, "snapMeters": 9},
  "to": {"lat": -8.11897, "lon": -34.90391, "snapMeters": 14},
  "steps": [
    {"name": "Avenida Marquês de Olinda", "meters": 410},
    {"name": "", "meters": 85}
  ],
  "geometry": {"type": "LineString", "coordinates": [[-34.87105, -8.06312], [-34.87190, -8.06330]]}
}
```

`from` e `to` são os pontos da rua onde a rota de fato começa e termina, com a
distância até o ponto pedido. Erros `422`: `no_street` (não há rua a até 500 m
de uma das pontas), `no_route` (as ruas lidas não ligam os pontos), `too_far`
(mais de 60 km em linha reta). São os três casos que o roteador de hoje já
distingue.

Sobre os modos: o índice de ruas já guarda toda via que tem `highway`,
inclusive calçadas e ciclovias. A pé e de bicicleta pedem um perfil novo (que
vias valem, a que velocidade, mão única ou não), e não um índice novo.

### `POST /v1/travel-times`

Quanto tempo daqui até cada um destes pontos? Recebe uma origem, até 50
destinos e o modo; devolve metros e segundos para cada destino, na ordem em
que vieram. A ideia é fazer uma busca só a partir da origem, e não 50 rotas.
Serve para ordenar farmácias por tempo andando e, no painel do gestor, para o
mapa de cobertura.

### `GET /v1/reach`

Até onde se chega em T minutos saindo daqui? Recebe `lat`, `lon`, `seconds` e
`mode`; devolve um polígono. É a mais trabalhosa das três, e é a que desenha a
cena do gestor.

## Transporte público

O OSM tem o trajeto das linhas como relações. Muitas não listam as paradas.
Por isso a pergunta que o código de hoje responde é geométrica, "que linhas
passam a até R metros deste ponto", e os endpoints seguem o dado:

- `GET /v1/transit/stops/nearby?lat=&lon=&radius=`: as paradas, com nome e
  distância. Padrão de 200 m, máximo de 2000 m, como hoje.
- `GET /v1/transit/lines/nearby?lat=&lon=&radius=`: as linhas cujo trajeto
  passa dentro do raio, com número, nome e operadora.
- `GET /v1/transit/connections?from_lat=&from_lon=&to_lat=&to_lon=&radius=`:
  as linhas que passam perto dos dois pontos, com o sentido em que ligam um ao
  outro. É o `between` de hoje.
- `GET /v1/transit/lines/search?q=`: linha por número ou nome.
- `GET /v1/transit/lines/{id}`: os sentidos da linha, o trajeto de cada um e
  as paradas, quando o mapa as tem.

Nenhum deles responde "que horas passa". Para isso faltam os horários, que o
OSM não tem ([05](05-dados.md)).

## Território

- `GET /v1/areas/at?lat=&lon=`: as áreas que contêm o ponto, da menor para a
  maior (bairro, município, estado).
- `GET /v1/areas?kind=neighborhood`: a lista de áreas de um tipo, dentro da
  área servida.
- `GET /v1/areas/{id}`: nome, tipo e contorno.

A primeira versão usa os limites administrativos do OSM. O valor para a
prefeitura aparece quando ela carrega as próprias divisões (região
político-administrativa, distrito sanitário, zona escolar): aí "a que unidade
este endereço pertence" vira uma chamada.

## Serviço

`GET /v1/meta` devolve a fonte e a data dos dados, a área servida, os limites
de cada endpoint e o texto de crédito que a página é obrigada a mostrar. É o
`/api/facts` de hoje com o que falta.

`GET /healthz` responde `200` quando as bases estão abertas. É para o proxy
reverso saber a que servidor mandar pedidos.

O tempo gasto em cada resposta sai do corpo (`millis`, hoje) e vai para o
cabeçalho padrão `Server-Timing`. A página inicial continua podendo mostrá-lo.

## Como o `/api/answer` de hoje se divide

| Hoje, dentro de `/api/answer` | Passa a ser |
|---|---|
| `a.cash`, `a.banks`, `b.cash`, `b.banks` | `GET /v1/places/nearby?categories=atm,bank`, uma chamada por ponto |
| `a.stops`, `b.stops` | `GET /v1/transit/stops/nearby` |
| `a.routes`, `b.routes` | `GET /v1/transit/lines/nearby` |
| `between` | `GET /v1/transit/connections` |
| `drive`, `driveProblem` | `GET /v1/routes`, com os problemas como erro `422` |
| `millis` | cabeçalho `Server-Timing` |

A página do mapa passa de uma chamada para até oito, em paralelo. O que se
perde: uma ida e volta vira várias, e a página espera a mais lenta. O que se
ganha: cada resposta pode ser guardada pelo proxy, cada endpoint tem o próprio
teste e a própria medida de tempo, e outra página reaproveita só o pedaço de
que precisa. O `/api/answer` fica até a página migrar e depois sai, para não
haver dois caminhos para manter.

## Como o código se organiza

```
cmd/geoserver/
  main.go        opções, abre as bases, sobe o servidor
  server.go      a tabela de rotas HTTP: uma linha por endpoint
  places.go      os handlers de /v1/places/*
  routes.go      o handler de /v1/routes
  transit.go     os handlers de /v1/transit/*
  params.go      leitores comuns: lat e lon, raio, categorias, limite
  respond.go     escreve JSON e erros
internal/geo/
  places/        Nearby, Along, Inside, Search, Get
  route/         já existe
  transit/       paradas, linhas, ligações
  addresses/
  areas/
```

A regra do endpoint vira regra do código: um handler lê os parâmetros, chama
**uma** função de um pacote e escreve a resposta. Se um handler precisa chamar
duas, falta um endpoint ou falta uma função no pacote.

## A ordem de construção

Cada fase termina com algo que se vê no site.

1. **Dividir o que existe.** `/v1/routes`, as três de transporte,
   `/v1/places/nearby` ainda só com caixa e banco, `/v1/meta`, `/healthz`.
   Nenhum dado novo; a página do mapa migra.
2. **Categorias.** Um índice de lugares por categoria. `/v1/categories`,
   proximidade com escolha, `/v1/places/inside`, `/v1/places/{id}`.
3. **Ao longo da linha.** `/v1/places/along`.
4. **Nome.** `/v1/places/search` e `/v1/categories?q=`.
5. **Endereço e território.** As duas de endereço, as três de áreas.
6. **Tempo e alcance.** Modos a pé e de bicicleta, `/v1/travel-times`,
   `/v1/reach`, as linhas de ônibus por nome e por identificador.

## O que fica de fora, de propósito

- Endpoint que mistura assuntos.
- Filtro livre por tag.
- Paginação.
- Trânsito ao vivo.
- Autenticação para leitura pública. O limite de pedidos por origem fica no
  proxy; chave de acesso, só para integrações entre sistemas, mais tarde.
- Escrita. Cadastrar, corrigir e denunciar lugares é outro módulo
  ([04](04-cadastro-de-lugares.md)).
