# 1. A visão

Pensando em voz alta: o que seria um aplicativo de cidade conectada que uma
prefeitura ou um governo de estado compraria.

## O que é

O serviço geográfico de uma cidade. Ele responde quatro tipos de pergunta:
onde fica, o que há perto, como chegar e a que parte da cidade um ponto
pertence. O morador pergunta por um mapa. Os outros sistemas da prefeitura
perguntam pela API. O gestor usa as mesmas respostas para ver onde falta
serviço.

## Por que uma prefeitura pagaria

O morador já tem mapa de graça no telefone. Ninguém no governo paga por mais
um. O que tem valor é o que o mapa gratuito não entrega:

1. **O que só o governo sabe.** Qual unidade de saúde atende qual rua, qual
   posto tem a vacina hoje, que negócio tem alvará, onde passa o limite do
   bairro, que rua fecha no sábado. O mapa gratuito mostra o que encontrou; a
   prefeitura é a fonte.

2. **A conta por consulta.** Quem embute um mapa comercial no aplicativo da
   cidade paga por pergunta feita. Pela tabela pública do Google Maps Platform
   (lida em 13/11/2026), a busca por proximidade custa US$ 32 por mil depois
   de 5 mil grátis no mês, e a rota custa US$ 5 por mil depois de 10 mil
   grátis. Com 100 mil buscas e 100 mil rotas num mês, a conta de tabela é de
   US$ 3.490. Com 1 milhão de cada, US$ 26.430. É preço de tabela, e governo
   grande negocia. O serviço próprio tem custo fixo: uma máquina. A base do
   Brasil inteiro deste projeto ocupa 6,78 GB e responde o que há em volta de
   um ponto em menos de um milissegundo.

3. **A localização do morador fica em casa.** Cada "o que há perto de mim"
   diz onde uma pessoa está. No serviço próprio essa pergunta não sai dos
   servidores da cidade. É um argumento de LGPD que o comprador entende sem
   explicação técnica.

4. **As mesmas respostas servem ao planejamento.** O motor que diz ao morador
   o caminho até o posto de saúde diz ao secretário quantos endereços ficam a
   mais de 15 minutos a pé de um posto. Esta é a cena que vende.

O que o mapa gratuito tem e este não terá: avaliações, fotos, horário de
pico, trânsito ao vivo. Não é para competir nisso.

## Quem usa

| Quem | O que faz | O que recebe |
|---|---|---|
| Morador | procura um serviço ou um lugar, pede o caminho | a resposta oficial, dentro do aplicativo que a cidade já tem |
| Dono de negócio | confirma que o lugar é dele, corrige horário e telefone | o selo de cadastro conferido pela prefeitura |
| Servidor da secretaria | mantém os lugares do governo, analisa pedidos e denúncias | uma fila de trabalho em vez de planilhas |
| Gestor | olha cobertura e demanda | mapa de onde falta serviço, com números |
| Outros sistemas | perguntam pela API | endereço conferido, bairro de um ponto, rota, vizinhança |

## O que Recife já tem

Três fatos mudam o desenho do produto.

**A prefeitura já tem a porta única.** O Conecta Recife foi criado pela
Emprel, a empresa municipal de informática, e lançado em julho de 2020. Em
2024 a prefeitura falava em mais de 1,7 milhão de pessoas cadastradas e em
80% de 650 serviços já disponíveis nele. O prefeito disse, em março de 2024:
"Proibi a criação de outros aplicativos na prefeitura". Em Recife, portanto,
o produto não pode ser mais um aplicativo. Ele entra por trás da porta que
existe: uma API e uma página de mapa que o Conecta Recife embute.

**O ônibus é metropolitano.** Quem administra o transporte da Região
Metropolitana é o Grande Recife Consórcio de Transporte (CTM), ligado ao
governo do estado. Ele lançou em 2026 o Rumo, site e aplicativo com horários,
itinerários, paradas e acompanhamento dos veículos. O cliente natural do
módulo de transporte é o consórcio, e não a prefeitura.

**Zeladoria já tem fornecedor no país.** O Colab é usado por prefeituras como
canal de pedidos de poda, buraco e iluminação. É uma referência de modelo de
venda (mensalidade por município) e não precisa ser copiado.

Consequências:

- O produto é um **serviço com uma página de mapa embutível**. Onde a cidade
  tem o próprio aplicativo, ele fica por trás. Onde não tem, a mesma página
  vira o site da cidade.
- "Cidade conectada" lembra demais "Conecta Recife". Serve como nome de
  trabalho; o produto precisa de outro.

## E o governo do estado

Hipóteses, ainda sem conferir com ninguém do governo:

- O estado cuida de coisas que atravessam municípios: transporte
  metropolitano, hospitais e regulação de leitos, escolas estaduais,
  delegacias, postos de atendimento. As perguntas são as mesmas, em outra
  escala: qual hospital está mais perto em tempo de viagem, e não em linha
  reta.
- A base já é do país inteiro. Uma instalação serve todos os municípios do
  estado. O estado contrata uma vez e oferece o mapa aos municípios que não
  têm equipe de informática. É o argumento mais forte para o estado, e o que
  mais precisa ser testado em conversa.

## As peças

| Peça | O que faz | Estado em 13/11/2026 |
|---|---|---|
| API geográfica | rotas, lugares, endereços, transporte, território | existe parte: rota de carro, caixas e bancos por perto, paradas e linhas por perto, tudo num endpoint só |
| Mapa do morador | página que usa a API; pode ser embutida | existe a página `/mapa/` |
| Cadastro de lugares | lugares oficiais, confirmação pelo dono, denúncias | imaginado em [04](04-cadastro-de-lugares.md) |
| Painel do gestor | cobertura, fila de verificação, o que se procura e não se acha | só ideia |
| Mais tarde | pedidos de zeladoria no mapa, avisos de interdição, rota de frota | só ideia |

## Três cenas para a demonstração

A demonstração do portfólio usa Recife e dados abertos. O que for inventado
aparece marcado como exemplo.

1. **Morador.** Digita "posto de saúde", vê os mais próximos e pede o caminho
   a pé. Usa categorias, proximidade e rota.
2. **Motorista.** Pede a rota do Marco Zero a Boa Viagem e marca "posto de
   combustível" e "restaurante". O mapa mostra os que ficam a até 50 m do
   caminho, na ordem em que aparecem. Usa rota e lugares ao longo da linha.
3. **Gestor.** Vê a cidade colorida pelo tempo a pé até a unidade de saúde
   mais próxima, com o número de endereços além de 15 minutos. Usa tempos de
   viagem e a base de endereços do IBGE.

As duas primeiras são a seção "Pontos de interesse" que o site já anuncia. A
terceira é a que um secretário mostraria ao prefeito.

## Como isto chega ao comprador

Não sou advogado; isto é um mapa do terreno para conferir com quem faz
licitação.

- O Marco Legal das Startups (Lei Complementar 182/2021, artigos 12 a 15)
  criou um caminho para o governo testar antes de comprar: uma licitação
  especial que termina num Contrato Público para Solução Inovadora (CPSI), de
  até 12 meses, prorrogável por mais 12. No texto de 2021 o teto era de
  R$ 1,6 milhão por contrato, e o contrato de fornecimento que pode vir depois
  ia até cinco vezes esse valor. Os valores podem ter sido atualizados.
- Há um preço de referência antigo para software de cidade vendido por
  mensalidade: Santo André contratou o Colab em 2018 por R$ 33 mil por mês,
  por 12 meses.
- Minha leitura, a conferir: quem assina é a secretaria de transformação
  digital ou a empresa de informática do município, e quem sente a dor é
  saúde, mobilidade ou planejamento. A demonstração precisa falar com o
  segundo grupo.

## Onde isto pode dar errado

- **Dado velho.** O OpenStreetMap depende de voluntários. Uma farmácia que
  fechou continua no mapa até alguém corrigir. O cadastro de lugares existe
  para isso, e dá trabalho.
- **Ônibus sem horário.** O OSM tem o trajeto das linhas e não tem horários.
  Sem os dados do consórcio, o módulo de transporte responde "que linha
  passa", e não "que horas passa".
- **Quem mantém.** Um mapa oficial desatualizado é pior que nenhum. A venda
  inclui convencer uma secretaria a manter os próprios lugares.
- **Venda lenta.** Governo compra devagar. A demonstração precisa valer por
  si como portfólio, mesmo que nenhuma prefeitura compre.
- **Uma pessoa só.** Suporte e continuidade pesam na decisão de um governo.
  Código simples, sem dependências e com custo de máquina baixo é a resposta
  possível, e é o que este projeto já pratica.

## Fontes

Lidas em 13/11/2026.

- Google Maps Platform, tabela de preços: <https://developers.google.com/maps/billing-and-pricing/pricing>
- Conecta Recife como porta única, 650 serviços, fala do prefeito (Movimento Econômico, 13/03/2024): <https://movimentoeconomico.com.br/tecnologia/2024/03/13/recife-quer-ser-a-1a-cidade-do-hemisferio-sul-servicos-publicos-100-digitais/>
- Conecta Recife, pessoas cadastradas e downloads (Folha de Pernambuco): <https://www.folhape.com.br/economia/x/322599/>
- Conecta Recife criado pela Emprel (Diario de Pernambuco, 27/10/2021): <https://www.diariodepernambuco.com.br/noticia/vidaurbana/2021/10/aplicativo-do-conecta-recife-se-consolida-como-hub-digital-da-prefeitu.html>
- Conecta Recife lançado em julho de 2020 (Diário Oficial do Recife, 15/04/2021): <https://www.recife.pe.leg.br/portal-da-transparencia/financas-publicas/demonstracoes-contabeis/DORecife054Edio15042021.pdf>
- Rumo, do Grande Recife (Diario de Pernambuco, 25/08/2026): <https://www.diariodepernambuco.com.br/vida-urbana/2026/08/11722174-grande-recife-lanca-rumo-plataforma-de-informacoes-para-passageiros-de-onibus-da-rmr.html>
- Governo do estado e o consórcio (Folha de Pernambuco): <https://www.folhape.com.br/noticias/com-um-reforco-de-100-veiculos-grande-recife-amplia-a-frota-de-onibus/170229/>
- Colab em prefeituras (Brasil 61): <https://brasil61.com/noticias/gestao-publica-colaborativa-tem-ajudado-prefeitura-nos-servicos-urbanos-inclusive-na-pandemia-bras201031>
- Colab em Santo André, preço (Diário do Grande ABC, 03/08/2018): <https://www.dgabc.com.br/Noticia/2915516/sto-andre-lanca-aplicativo-de-zeladoria>
- CPSI, limites de valor (Conjur, 08/08/2021): <https://www.conjur.com.br/?p=379536>
- CPSI, prazo (LC 182/2021, art. 14): <https://www.legjur.com/legislacao/art/lec_00001822021-14>

Os números deste projeto (6,78 GB, tempos de resposta) foram medidos na
máquina do autor com o Brasil inteiro e estão no README da raiz.
