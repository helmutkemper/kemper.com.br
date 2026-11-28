# 5. Os dados

De onde viria cada resposta, em que condição cada fonte pode ser usada e o que
ainda não foi olhado de perto.

## As fontes

| Fonte | O que traz | O que alimenta | Olhei o arquivo? |
|---|---|---|---|
| OpenStreetMap, extrato do Brasil | ruas, lugares mapeados por voluntários, trajeto das linhas de ônibus, limites administrativos | rotas, lugares sem conferência, transporte, território | sim, é a base do projeto |
| CNEFE, do IBGE (Censo 2022) | 106,8 milhões de endereços, todos com coordenada, com o tipo de uso e o nome do estabelecimento | busca de endereço com número; contagem de endereços para o mapa de cobertura | não |
| CNES, do Ministério da Saúde | todos os estabelecimentos de saúde, com tipo, endereço e coordenada | hospitais e postos, como lugares oficiais | não |
| Catálogo de Escolas, do Inep | escolas da educação básica, com endereço, telefone e coordenada | escolas, como lugares oficiais | não |
| CNPJ, da Receita Federal (dados abertos) | cada estabelecimento com endereço, atividade e situação; sócios com CPF mascarado | o cadastro de negócios licenciados | não |
| Rumo, do Grande Recife | linhas, paradas, horários e posição dos ônibus da Região Metropolitana | o que falta ao módulo de transporte: horário | só as notícias |
| Portal de dados abertos do Recife | faixas e corredores de ônibus, contagens e velocidades da CTTU, acidentes | camadas da cidade; perfil de velocidade por hora | só o catálogo |

## OpenStreetMap e a licença

O dado do OSM pode ser usado para qualquer fim, inclusive comercial e de
governo. A licença (ODbL) cobra duas coisas:

- **Crédito.** Quem vê o mapa ou usa a busca precisa ficar sabendo que o dado
  é do OpenStreetMap, com um link para a página de direitos autorais dele.
- **Compartilhar pela mesma licença.** Quem melhora a base do OSM e põe o
  resultado em uso público tem de oferecer a base melhorada sob a mesma
  licença. O mapa desenhado a partir dela pode ter outra licença; a base, não.

O ponto que pesa no desenho é a mistura com dados que não são do OSM. A
orientação da fundação do OSM: os dois conjuntos continuam independentes
enquanto, para um mesmo tipo de dado numa mesma região, tudo vier do OSM ou
nada vier dele. O exemplo que ela dá: telefones de restaurantes coletados por
você e ligados aos restaurantes do OSM por referência continuam sendo seus.

Daí saem duas regras para o produto:

1. **Uma fonte por categoria e região.** Em Recife, postos de saúde vêm do
   cadastro oficial ou do OSM, e nunca dos dois fundidos numa tabela.
2. **O que o dono informa fica em tabela própria,** ligado ao lugar pelo
   identificador. Horário e telefone informados pelo dono não viram dado do
   OSM.

Se a prefeitura preferir fundir as fontes, a camada fundida precisa ser
oferecida sob a ODbL. Para um governo com política de dados abertos isso pode
ser aceitável. Não sou advogado; a decisão merece um.

## Endereços com número

O OSM tem os nomes das ruas. Número de imóvel depende de alguém ter mapeado, e
no Brasil isso costuma ser a parte fraca (a medir em Recife).

O CNEFE cobre essa falta. No Censo 2022 o IBGE registrou, pela primeira vez, a
coordenada de cada endereço visitado, e publica o cadastro por estado e por
município. A precisão das coordenadas varia de endereço para endereço, e o
cadastro diz qual é. É a fonte que faz `precision: "number"` ser verdade na
busca de endereços.

O mesmo cadastro serve à cena do gestor: contar quantos endereços residenciais
ficam além de 15 minutos de um posto de saúde.

## Lugares oficiais

O CNES tem campo de latitude e longitude, e quem preenche é o município. A
qualidade varia com o cuidado de cada um: a equipe do CNES avisa que a
localização só fica certa com cinco casas depois da vírgula. Antes de confiar,
medir quantos estabelecimentos do Recife têm coordenada que cai dentro do
Recife.

As coordenadas do Catálogo de Escolas são coletadas pelo Inep e revistas de
tempos em tempos.

## Negócios

Os dados abertos do CNPJ são publicados em arquivos por assunto: empresas,
estabelecimentos, sócios. Para o mapa interessa o de estabelecimentos:
endereço, atividade (CNAE) e situação cadastral. O de sócios traz o nome e a
qualificação, com o CPF mascarado.

Para a conferência de verdade (o CPF de quem entrou é de um sócio?) existe a
consulta de CNPJ que a Receita oferece a órgãos públicos pelo Conecta gov.br,
com o quadro de sócios. Em 13/11/2026 ela aparecia como disponível para órgãos
federais e estaduais. Para municípios, o programa aceita capitais e cidades
com mais de 500 mil habitantes, e a lista de serviços mostrada a eles não
incluía a consulta de CNPJ. O caminho mais curto para uma prefeitura é o
próprio cadastro mercantil.

O cuidado com os microempreendedores individuais está em
[04](04-cadastro-de-lugares.md).

## Transporte

O OSM tem o trajeto das linhas, e nenhum horário. Não encontrei os horários da
Região Metropolitana do Recife publicados em formato aberto (GTFS). O Rumo
mostra horários e a posição dos veículos, então o dado existe dentro do
consórcio. Chegar a ele é uma conversa, e não um download.

Trânsito ao vivo não tem fonte aberta. O que há no portal do Recife são
contagens e velocidades antigas da CTTU, que serviriam para um perfil de
velocidade por hora do dia.

## O que medir antes de prometer

Cada número abaixo sai da base que já está na máquina, com uma ferramenta
pequena que ainda não existe:

- quantas farmácias, postos de combustível, restaurantes e padarias o OSM tem
  dentro do Recife;
- quantos endereços do OSM no Recife têm número;
- quantas linhas de ônibus o OSM tem na Região Metropolitana, contra as do
  consórcio;
- como os postos de saúde estão marcados no OSM, para fechar a regra da
  categoria.

Se o OSM tiver 30 farmácias numa cidade que tem centenas, a demonstração
precisa de outra fonte para farmácia, ou de outra categoria para a cena.

## Fontes

Lidas em 13/11/2026.

- OSM, perguntas sobre a licença: <https://osmfoundation.org/wiki/Licence/Licence_and_Legal_FAQ>
- OSM, como dar o crédito: <https://osmfoundation.org/wiki/Licence/Attribution_Guidelines>
- OSM, mistura com outros dados: <https://wiki.openstreetmap.org/wiki/Collective_Database_Guideline>
- CNEFE, 106,8 milhões de endereços (Agência Gov, 06/2024): <https://agenciagov.ebc.com.br/noticias/202406/censo-2022-brasil-tem-106-8-milhoes-de-enderecos-e-22-8-deles-nao-tem-numero>
- CNEFE, página do IBGE: <https://www.ibge.gov.br/estatisticas/sociais/populacao/38734-cadastro-nacional-de-enderecos-para-finsestatisticos.html>
- CNEFE, divulgação por estado e município: <https://agenciadenoticias.ibge.gov.br/agencia-noticias/2012-agencia-de-noticias/noticias/40319-ibge-divulga-em-fortaleza-em-14-de-junho-os-resultados-do-censo-demografico-2022-cadastro-nacional-de-enderecos-para-fins-estatistico>
- CNEFE, precisão das coordenadas: <https://www.ibge.gov.br/singedlab/dados-apoio-rs_populacao-residente.php>
- CNES, coordenadas preenchidas pelo município (Conasems): <https://portal.conasems.org.br/orientacoes-tecnicas/noticias/6308_localizacao-e-horario-de-funcionamento-de-estabelecimentos-de-saude-registrados-no-cnes-serao-disponibilizados-via-google-mapas>
- Catálogo de Escolas, coordenadas (documentação do pacote geobr): <https://rdrr.io/cran/geobr/man/read_schools.html>
- CNPJ, o que há em cada arquivo: <https://github.com/aphonsoar/Receita_Federal_do_Brasil_-_Dados_Publicos_CNPJ/>
- CNPJ, CPF mascarado (Atlas Público): <https://atlaspublico.com.br/guias/socios-de-uma-empresa-e-outras-empresas>
- Conecta gov.br, consulta de CNPJ: <https://www.gov.br/conecta/catalogo/apis/consulta-cnpj>
- Conecta gov.br para estados e municípios: <https://www.gov.br/governodigital/pt-br/infraestrutura-nacional-de-dados/interoperabilidade/conecta-gov.br/conecta-para-estados-e-municipios>
- Rumo (Diário do Transporte, 25/08/2026): <https://diariodotransporte.com.br/2026/08/25/plataforma-rumo-ganha-novas-funcionalidades-em-lancamento-oficial-pelo-grande-recife-consorcio-de-transportes-metropolitanos-ctm/amp/>
- Faixas e corredores de ônibus do Recife: <https://dados.recife.pe.gov.br/en_GB/dataset/faixas-e-corredores-de-onibus/resource/0fecaf92-2a7a-42d0-ab33-820075f14d7d>
