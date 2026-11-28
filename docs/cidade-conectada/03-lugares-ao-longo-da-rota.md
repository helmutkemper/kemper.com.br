# 3. Lugares ao longo da rota

A função: o usuário pede uma rota, escolhe o que procura (posto de
combustível, restaurante) e recebe os lugares que ficam a até 50 m do caminho,
na ordem em que aparecem.

O endpoint é `POST /v1/places/along`. O contrato está em
[02](02-api-geografica.md); aqui ficam a geometria e as decisões.

> **Feito em 13/11/2026.** O que ficou diferente deste texto: o formato é o
> do [06](06-padrao-json.md) (`alongMeters`, `meters` e `side` ao lado do
> lugar; a linha em pares `[lon, lat]`); o raio vai de 10 a 500 m; a linha, até
> 150 km. A área em volta da linha é desenhada por outro endpoint,
> `POST /v1/corridors`, e o painel a mostra quando se pede. A busca mede a
> distância, como este texto propõe; o polígono é só o desenho dela.

## A ideia de partida

Uma rota é uma sequência de trechos retos, cada um de um ponto A a um ponto B.
A ideia: montar um retângulo em volta de cada trecho, com 50 m para cada lado,
e devolver os lugares que caem dentro de algum retângulo.

Está quase certo. Falta um canto.

## O canto que o retângulo deixa de fora

Numa curva, o retângulo do trecho que chega termina na esquina, e o do trecho
que sai começa nela. Do lado de dentro da curva os dois se sobrepõem. Do lado
de fora sobra um canto que não pertence a nenhum:

```
                      +---------+
                      |         |
                      |    ^    |
                      |    |    |    retângulo do trecho 2
                      |    |    |
  +-------------------+    |    |
  |                        |    |
  |  trecho 1  ----------> V----+
  |                        | .  .  .
  +------------------------+       .
     retângulo do trecho 1 .   P   .   <- o canto que os dois deixam de fora
                           . . . . .
```

P está a 35 m da esquina V, portanto a menos de 50 m da rota, e fica fora dos
dois retângulos: passou do fim do trecho 1 e está antes do começo do trecho 2.
Numa curva de 90 graus esse canto é um quarto de círculo de 50 m de raio,
quase 2 mil m². E esquina é onde os postos de combustível costumam ficar.

## A medida certa

Em vez de perguntar "o lugar está dentro do retângulo?", perguntar "a que
distância o lugar está do trecho?". O conjunto dos pontos a até 50 m de um
trecho é o retângulo com um meio círculo em cada ponta. Os meios círculos de
dois trechos vizinhos cobrem o canto de fora de qualquer curva.

A conta já existe no projeto. `internal/geo/distance` mede a distância de um
ponto a um trecho e diz em que posição do trecho fica o ponto mais próximo
(`Nearest`); o roteador usa isso para entrar numa rua no meio do quarteirão.

## O retângulo continua útil

Como primeiro filtro. Medir a distância exata custa mais do que comparar
coordenadas, então cada trecho ganha uma caixa: o retângulo alinhado com o
norte que contém o trecho, aumentado em 50 m para cada lado. A caixa serve
para escolher as células do índice que precisam ser lidas. Só os lugares
dessas células passam pela medida exata.

É o mesmo desenho do índice de hoje: a caixa escolhe os candidatos, a distância
decide.

## Como se calcula

1. Percorrer a linha e anotar, para cada trecho, quantos metros já foram
   andados até o começo dele.
2. Juntar as células do índice tocadas pelas caixas de todos os trechos, sem
   repetir. As células têm um centésimo de grau, cerca de 1,1 km; uma rota de
   8 km toca de dez a vinte.
3. Ler, dessas células, os lugares das categorias pedidas.
4. Para cada lugar, achar o trecho mais próximo e guardar três números: a
   distância até a linha, a posição ao longo dela e o lado.
5. Ficar com os que estão a até D metros, ordenar pela posição ao longo da
   linha e cortar no limite.

No passo 4, um lugar só precisa ser comparado com os trechos cujas caixas
tocam a célula dele, e não com a rota inteira.

## O que volta para cada lugar

| Campo | O que é | Para que serve |
|---|---|---|
| `along` | metros do começo da linha até o ponto dela mais próximo do lugar | ordenar; dizer "daqui a 1,2 km" |
| `offset` | metros entre o lugar e a linha | desempatar; mostrar o quanto se sai do caminho |
| `side` | `left` ou `right`, para quem percorre a linha | no Brasil, o que está à direita não exige retorno |

## Decisões

### O endpoint recebe a linha, e não A e B

Receber A e B faria o endpoint calcular a rota por dentro: duas funções num
endpoint só, e duas contas de rota por tela (uma para desenhar, outra aqui).

Recebendo a linha, ele não sabe o que é uma rota. Isso o deixa útil para
linhas que não vieram do roteador: o trajeto de uma linha de ônibus, uma
avenida inteira, o percurso de um bloco, um trecho em obra, um rastro de GPS.

### O formato da linha

Três opções, com uma rota de 3,9 km medida no mapa de Mônaco (o único que há
no ambiente onde estes textos foram escritos; 196 pontos, uns 50 por
quilômetro):

| Opção | Tamanho do pedido | A favor | Contra |
|---|---|---|---|
| A `geometry` GeoJSON que `/v1/routes` devolveu, sem mexer | 4.466 bytes | nenhum código novo na página; um formato só na API | cerca de 1,1 kB por quilômetro: uns 34 kB numa rota de 30 km |
| Linha codificada (o formato "polyline", precisão 5) | 517 bytes | oito vezes menor | um formato a mais, com codificador na página e decodificador no servidor |
| Um identificador de rota guardado no servidor | dezenas de bytes | o menor pedido | o servidor passa a ter memória; com vários servidores atrás de um proxy, o segundo não conhece a rota que o primeiro calculou |

Recomendação: começar com GeoJSON, medir com as rotas de Recife, e só trocar
pela linha codificada se o tamanho do pedido pesar na rede do celular. O
identificador de rota fica de fora: ele cobra o preço justamente quando o
serviço precisar crescer.

### O lugar é um ponto

Um lugar desenhado no mapa como área (um posto com o contorno do terreno, um
shopping) entra no índice de hoje pelo centro. Um shopping cuja fachada dá
para a rua, mas cujo centro está a 80 m dela, não aparece com D de 50 m.

Opções: medir pelo centro (simples; perde lugares grandes) ou pelo ponto do
contorno mais próximo da linha (exato; lê o contorno de cada candidato).
Começar pelo centro, medir em Recife quantos postos e supermercados ficam de
fora, e decidir com o número na mão.

### A rota que passa duas vezes

Ida e volta pela mesma avenida passam duas vezes pelo mesmo posto. O lugar
aparece uma vez só, na primeira passagem (o menor `along`), porque a pergunta
de quem dirige é "qual o próximo".

### Limites

D de 50 m por padrão e no máximo 500 m. Linha de até 100 km e 10 mil pontos.
De 1 a 10 categorias. No máximo 200 lugares na resposta.

## O que os 50 m não dizem

Distância em linha reta não é acesso. A 30 m da rota pode haver um posto do
outro lado do canteiro central, numa rua paralela atrás de um muro ou na outra
margem de um canal. O campo `side` resolve o caso mais comum: a página pode
destacar o que está à direita.

A resposta completa é o desvio: quanto tempo a mais a viagem leva passando
pelo lugar. Isso é outra pergunta, com outro custo (uma busca a partir da
origem e outra a partir do destino), e fica para depois de `/v1/travel-times`.
Não entra neste endpoint.

## Outros usos, que interessam à cidade

- **Rua que vai fechar.** No Carnaval de 2026 os bloqueios programados pela
  CTTU mexeram no itinerário e nos pontos de embarque de 120 linhas de ônibus.
  A linha das ruas bloqueadas, com D de 100 m e as categorias escola, hospital
  e posto de saúde, diz quem precisa ser avisado.
- **Linha de ônibus.** O que há a até 200 m do trajeto de uma linha: é o que
  aquela linha serve.
- **Obra.** Que comércios ficam ao longo do trecho que vai entrar em obra.

Nenhum desses usos pede código a mais. É o ganho de o endpoint não saber o que
é uma rota.

## Como testar

Do jeito que o projeto já testa o índice: a resposta rápida tem de ser igual à
de uma versão lenta e óbvia. A versão lenta mede a distância de todos os
lugares da categoria a todos os trechos da linha. Os casos que não podem
faltar:

- o lugar no canto de fora de uma curva (o P do desenho);
- o lugar exatamente a D metros;
- a linha de um ponto só e a linha com pontos repetidos;
- a linha que cruza a divisa de duas células do índice;
- a rota de ida e volta pelo mesmo caminho;
- o lugar à esquerda e o lugar à direita.

## Fontes

- Bloqueios do Carnaval de 2026 e as 120 linhas (Portal de Prefeitura): <https://portaldeprefeitura.com.br/pernambuco/carnaval-2026-confira-as-mudancas-de-itinerario-em-linhas/614574/>
- A medida da rota de Mônaco foi feita em 13/11/2026 com o `geoserver` deste
  projeto, entre os pontos 43,7272 N 7,4160 L e 43,7490 N 7,4370 L. Para ter
  uma ideia em Recife, com o servidor de pé:

  ```sh
  curl -s 'http://localhost:8080/api/answer?lat=-8.0631&lon=-34.8711&to_lat=-8.1190&to_lon=-34.9040' | wc -c
  ```

  O número é o da resposta inteira, e não só o da linha. Em Mônaco a linha
  ocupava 4.466 dos 7.815 bytes.
