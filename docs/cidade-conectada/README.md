# Cidade conectada

Um produto imaginado: o serviço geográfico de uma cidade, para ser vendido a
prefeituras e a governos de estado. Estes arquivos registram a conversa de 13
de novembro de 2026. Quase nada aqui tem código; o que tem está listado logo
abaixo.

## O que já existe

- Dezenove endpoints no formato do [06](06-padrao-json.md), com o código em
  `internal/api`: categorias, lugares perto de um ponto, lugares ao longo de
  uma linha, a área em volta de uma linha, rota de carro, ruas pelo nome, as
  ruas por onde um carro pode andar em volta de um ponto, as construções em
  volta de um ponto, paradas e linhas de ônibus perto de um ponto, o trajeto de uma linha,
  linhas que ligam dois pontos, os dados que o servidor tem, o que cada
  endpoint respondeu desde que o servidor subiu, o que foi respondido a
  cada 15 minutos das últimas 24 horas, quantas vezes cada página do site
  foi aberta, o espaço que os dados
  ocupam no disco, o espaço livre nesse disco, o que o programa ocupa da
  máquina, e o limite de uso com os pedidos que ele barrou. A lista está no 06.
- Limite de uso por visitante no que é perguntado em `/v1`: tantos pedidos de
  uma vez, devolvidos aos poucos por minuto; além disso, `429`.
- Os endpoints antigos (`/api/answer`, `/api/facts`) e a página `/mapa/`
  saíram: tudo o que faziam é pedido aos endpoints novos.
- Uma página de teste para cada demonstração, debaixo de `/painel/`: pontos de
  interesse, rota, faixa, na rota, busca de rua, paradas, ônibus e
  construções. Cada uma monta o pedido e mostra o retorno json, o tempo e o
  resultado no mapa. A da faixa está fora da lista da página inicial por
  enquanto; continua no seu endereço, `/painel/faixa/`. Também fora da
  lista, no seu endereço, fica a página de teste das ruas por onde um carro
  pode andar, `/painel/malha/`, feita para o jogo de corrida. A das
  construções, `/painel/construcoes/`, feita para o jogo também, está na
  lista, logo acima dele. Em
  `/painel/`, sem link, ficam os nove primeiros endpoints juntos.
- Uma página de observabilidade, em `/observabilidade/`: quantas vezes cada
  página do site foi aberta e quando foi a última; quantos pedidos cada
  endpoint recebeu, quantos deram erro, o tempo (mediana, 95% e o mais
  lento) e os bytes enviados e recebidos, lidos de `/v1/metrics/requests` a
  cada dois segundos, com o que a própria página pede numa tabela à parte,
  fora dos totais, para que deixá-la aberta não mude os números; três gráficos das últimas 24 horas, a cada 15 minutos
  (pedidos, tempo de resposta e bytes enviados); o tamanho de cada arquivo
  da pasta de dados e o espaço livre no disco; e a memória do programa.
- O servidor se instala sozinho: sobe, já responde, e se a pasta de dados
  está incompleta ele mesmo baixa o arquivo do mapa, grava os arquivos,
  apaga o arquivo baixado, que ninguém mais lê, monta o índice e recorta o
  mapa. Enquanto isso cada página do site
  aparece bloqueada, debaixo de uma janela que mostra a instalação (os
  passos, qual está em andamento e quanto do arquivo já foi baixado ou
  lido, lidos de `/v1/setup/steps` a cada segundo), e as consultas
  respondem "ainda não". Quando termina, a janela some e o site fica livre
  para uso, no mesmo endereço, sem reiniciar. Se falhar, tenta de novo
  sozinho: em até 15 minutos, ou, quando o arquivo baixado chega estragado
  e é preciso baixar tudo outra vez, com espera que dobra a cada vez, até 1
  hora. O `geosetup` continua existindo para fazer o mesmo trabalho sem
  servidor.
- Como o arquivo do OpenStreetMap vira os arquivos da pasta de dados, byte a
  byte, está em [../data-files](../data-files/README.md); o passo a passo de
  cada busca, no README da raiz, em "How a search works". Os dois em inglês.
- Catorze categorias, uma regra do OpenStreetMap cada. Ao montar o índice, o
  `geosetup` escreve quantos lugares de cada uma a base tem.

## Em poucas linhas

- O morador já tem mapa de graça. A prefeitura paga pelo que só ela tem (os
  serviços dela, os negócios que licenciou, as divisões da cidade), servido
  por um mapa que é dela: sem preço por consulta e sem mandar a localização do
  morador para fora.
- Recife já tem a porta única, o Conecta Recife. O produto entra por trás
  dela, como API e página de mapa embutível, e não como mais um aplicativo.
- O núcleo é uma API com um endpoint por pergunta. Uma parte existe hoje,
  junta num endpoint só, e a primeira fase é separá-la.
- O cadastro de lugares é onde a prefeitura pode ser melhor que o Google: ela
  sabe quem é a pessoa e tem o registro do negócio.

## Os arquivos

| Arquivo | A pergunta que responde |
|---|---|
| [01-visao.md](01-visao.md) | O que é o produto, quem compraria e por quê? |
| [02-api-geografica.md](02-api-geografica.md) | Quais são os endpoints da parte geográfica? |
| [03-lugares-ao-longo-da-rota.md](03-lugares-ao-longo-da-rota.md) | Como achar o que fica a 50 m de uma rota? |
| [04-cadastro-de-lugares.md](04-cadastro-de-lugares.md) | Como o Google confere um cadastro, e como uma prefeitura faria? |
| [05-dados.md](05-dados.md) | De onde vem cada dado, e em que condição pode ser usado? |
| [06-padrao-json.md](06-padrao-json.md) | Que formato toda resposta tem? |

## Decisões que faltam

Cada uma está explicada no arquivo indicado. A recomendação vem primeiro. Duas
já foram tomadas: a 3 (começou pelas categorias e pela proximidade, e o
`/api/answer` já foi dividido), a 4 (a linha vai como a rota a devolveu, em
pares `[lon, lat]`), a 5 (pelo centro, por enquanto) e a 6 (parada de ônibus
ficou fora das categorias).

1. **A forma do produto** ([01](01-visao.md)). Serviço por trás do aplicativo
   que a cidade já tem; ou aplicativo próprio.
2. **O nome.** "Cidade conectada" é nome de trabalho e lembra "Conecta
   Recife".
3. **A primeira fase** ([02](02-api-geografica.md)). Dividir o `/api/answer`
   de hoje em endpoints de uma pergunta, sem dado novo; ou começar pelas
   categorias.
4. **Como a linha chega a `/v1/places/along`** ([03](03-lugares-ao-longo-da-rota.md)).
   A geometria GeoJSON que a rota devolveu; ou a linha codificada, oito vezes
   menor e com um formato a mais.
5. **Como medir a distância de um lugar grande** ([03](03-lugares-ao-longo-da-rota.md)).
   Pelo centro, e medir o que se perde; ou pelo contorno desde o começo.
6. **Parada de ônibus fora da lista de categorias** ([02](02-api-geografica.md)).
   Fora, para haver um caminho só; ou dentro.
7. **Uma fonte por categoria e região** ([05](05-dados.md)). É o que mantém os
   dados da prefeitura separados da licença do OpenStreetMap.
8. **A demonstração do cadastro** ([04](04-cadastro-de-lugares.md)). Negócios
   inventados em ruas de verdade e login simulado; ou CNPJ real, só de
   categorias com porta para a rua.

## Convenções

Os textos estão em português. Os nomes de endpoints, parâmetros e campos estão
em inglês, como no código.

## Como estes textos foram conferidos

- O que se diz sobre Google, gov.br, bases públicas e preços veio de páginas
  lidas em 13/11/2026. Cada arquivo lista as suas no fim.
- O que se diz sobre o código de hoje foi lido no código nessa data.
- Há uma medida nova, a do tamanho de uma rota, feita com o mapa de Mônaco. As
  outras medidas citadas são as do README da raiz.
- Não foi conferido: nada foi conversado com alguém de prefeitura ou de
  governo; nenhum arquivo das bases públicas foi aberto; os pontos de
  licitação e de licença não passaram por advogado. Cada arquivo marca as
  próprias hipóteses.
