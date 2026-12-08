package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"portfolio/internal/api"
	"portfolio/internal/geo/fullscan"
	"portfolio/internal/geo/importer"
	"portfolio/internal/geo/nearby"
	"portfolio/internal/geo/nodestore"
	"portfolio/internal/geo/pbf/pbftest"
	"portfolio/internal/geo/relstore"
	"portfolio/internal/geo/route"
	"portfolio/internal/geo/waystore"
	"portfolio/internal/visits"
)

// site imports a street 660 m long, running east from the origin, with a cash
// machine and a bus stop at its start and a bus line along it, and returns
// the handler serving it.
func site(t *testing.T) http.Handler { return siteWithTiles(t, nil, "") }

// siteWithTiles is site with a file of map tiles, or none.
func siteWithTiles(t *testing.T, mapTiles *tiles, online string) http.Handler {
	t.Helper()
	return siteWith(t, mapTiles, online, api.Budget{}) // no limit: these tests ask as fast as they can
}

// siteWith is siteWithTiles with a limit to what one visitor may ask.
func siteWith(t *testing.T, mapTiles *tiles, online string, budget api.Budget) http.Handler {
	t.Helper()
	return siteSeen(t, mapTiles, online, budget, nil, "") // the visits are not counted
}

// siteSeen is siteWith with the visits to its pages counted, and told to
// who has a key.
func siteSeen(t *testing.T, mapTiles *tiles, online string, budget api.Budget, seen *visits.Counter, key string) http.Handler {
	t.Helper()
	nodes := []pbftest.Node{
		{ID: 1, LatE7: -80_000_000, LonE7: -349_000_000},
		{ID: 2, LatE7: -80_000_000, LonE7: -348_940_000},
		{ID: 3, LatE7: -80_001_000, LonE7: -349_000_000, Tags: [][2]string{{"amenity", "atm"}, {"operator", "Banco do Brasil"}}},
		{ID: 4, LatE7: -80_000_500, LonE7: -348_999_000, Tags: [][2]string{{"highway", "bus_stop"}, {"name", "Parada <b>1</b>"}}},
		{ID: 5, LatE7: -80_002_000, LonE7: -349_001_000, Tags: [][2]string{{"amenity", "bank"}}},
	}
	ways := []pbftest.Way{{ID: 10, Refs: []int64{1, 2}, Tags: [][2]string{{"highway", "residential"}, {"name", "Rua Um"}}}}
	relations := []pbftest.Relation{{ID: 100, Members: []pbftest.Member{{Type: 1, ID: 10}},
		Tags: [][2]string{{"type", "route"}, {"route", "bus"}, {"ref", "042"}, {"from", "Centro"}, {"to", "Praia"}}}}
	file, err := pbftest.EncodeBytes(nodes, pbftest.Options{Dense: true, Sorted: true, Ways: ways, Relations: relations})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := importer.Import(context.Background(), bytes.NewReader(file), dir, importer.Options{}); err != nil {
		t.Fatal(err)
	}
	var stores fullscan.Stores
	if stores.Nodes, err = nodestore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Nodes.Close() })
	if stores.Ways, err = waystore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Ways.Close() })
	if stores.Relations, err = relstore.Open(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stores.Relations.Close() })
	if _, err := nearby.Build(stores, dir); err != nil {
		t.Fatal(err)
	}
	index, err := nearby.Open(dir, stores)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	return handler(dir, index, route.Router{Stores: stores, Index: index}, mapTiles, online, budget, seen, key)
}

func get(t *testing.T, site http.Handler, method, address string) (int, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	site.ServeHTTP(recorder, httptest.NewRequest(method, address, nil))
	return recorder.Code, recorder.Body.String()
}

func TestPageAndPaths(t *testing.T) {
	site := site(t)

	// The home page: who made the site, what the server holds, and the way
	// to the demonstrations. Everything it loads comes from this server; the
	// only other addresses in it are links for people to follow. What it
	// asks, it asks of the endpoints under /v1.
	status, home := get(t, site, "GET", "/")
	if status != http.StatusOK || !strings.Contains(home, "<h1>") || !strings.Contains(home, "/v1/dataset") || !strings.Contains(home, "/v1/transit/stops/nearby") ||
		!strings.Contains(home, `href="/painel/pontos-de-interesse/"`) || !strings.Contains(home, `href="/painel/rota/"`) || strings.Contains(home, "/painel/faixa/") || !strings.Contains(home, `href="/painel/na-rota/"`) || !strings.Contains(home, `href="/painel/ruas/"`) || !strings.Contains(home, `href="/painel/paradas/"`) || !strings.Contains(home, `href="/painel/onibus/"`) || strings.Contains(home, `href="/painel/"`) || strings.Contains(home, "Onde morar") ||
		!strings.Contains(home, `href="/assets/site.css"`) || strings.Contains(home, "/api/") || strings.Contains(home, "/mapa") {
		t.Errorf("home page: status %d, %d bytes", status, len(home))
	}
	// The strip at the top of the home page stays in sight while the page
	// runs under it: the class "sections" does it, in the style sheet, and
	// only it. The strip has a link to each section of the page, in the
	// order of the page, the last one, the way to reach him, as a button;
	// the script marks the one being read. The other pages keep the strip
	// they had.
	strip := home[strings.Index(home, `<header class="masthead sections">`):]
	strip = strip[:strings.Index(strip, "</header>")]
	if !strings.Contains(strip, `<a class="name" href="/" aria-current="page">Helmut Kemper</a>
  <nav aria-label="Seções">
    <a href="#demonstracoes">Demonstrações</a>
    <a href="#experiencia">Experiência</a>
    <a href="#numeros">Números</a>
    <a class="reach" href="#contato">Contato</a>
  </nav>`) || strings.Count(home, `class="masthead`) != 1 {
		t.Errorf("the strip of the home page is not its name and a link to each section, the last as a button:\n%s", strip)
	}
	last := 0
	for _, section := range []string{"demonstracoes", "experiencia", "numeros", "contato"} {
		at := strings.Index(home, `<section id="`+section+`">`)
		if at < last || at < 0 {
			t.Errorf("the section %q is not in the page, or not in the order of the strip: at %d after %d", section, at, last)
		}
		last = at
	}
	if strings.Count(home, `<section id="`) != 4 || !strings.Contains(home, "link.setAttribute('aria-current', 'location')") || !strings.Contains(home, "querySelectorAll('.masthead.sections nav a')") {
		t.Errorf("the home page has %d sections with a name, want the 4 of the strip, or its script does not mark the one being read", strings.Count(home, `<section id="`))
	}
	_, sheet := get(t, site, "GET", "/assets/site.css")
	if strings.Count(sheet, "position: sticky") != 1 || !strings.Contains(sheet, ".masthead.sections { position: sticky; top: 0;") || strings.Count(sheet, "scroll-margin-top") != strings.Count(sheet, ".masthead.sections ~ .page [id] { scroll-margin-top") ||
		!strings.Contains(sheet, `.masthead.sections nav a[aria-current="location"]`) || !strings.Contains(sheet, ".masthead.sections { top: -2.65rem;") {
		t.Errorf("the style sheet does not hold in sight the strip of the home page, and only it")
	}
	for name, other := range map[string][]byte{"panel.html": panelPage, "observability.html": observabilityPage, "game.html": gamePage} {
		if !strings.Contains(string(other), `<header class="masthead">`) || strings.Contains(string(other), "masthead sections") {
			t.Errorf("%s: its strip is not the one it had", name)
		}
	}
	// It opens with who made it, what he is looking for and where he has
	// worked, and with the ways to reach him and to read the code of this
	// site: nothing about the map, which is one of the things the site has.
	// The name of the tab and what a pasted link shows say the same.
	// Where his profile is, as the profile itself says, and where the code
	// of the site is.
	const profile = "https://www.linkedin.com/in/helmut-kemper-93a5441b"
	const code = "https://github.com/helmutkemper/kemper.com.br"
	opening, demos := strings.Index(home, `<div class="opening">`), strings.Index(home, `<section id="demonstracoes">`)
	if opening < 0 || demos < opening {
		t.Fatalf("the home page is not an opening and then the demonstrations: at %d, %d", opening, demos)
	}
	for _, part := range []string{"<h1>25 anos fazendo software rápido e barato de manter.</h1>",
		`<p class="who">Sou desenvolvedor, hoje principalmente em Go. Procuro uma vaga de desenvolvimento em Go ou de gerência de software.</p>`,
		`<p class="who">Fui líder técnico na TradersClub, na Certsys, na Ahgora e na Overalt, e desenvolvedor Go na CI&amp;T.</p>`,
		`href="#demonstracoes"`, `href="` + profile + `"`, `<a href="` + code + `">Código deste site no GitHub</a>`} {
		if !strings.Contains(home[opening:demos], part) {
			t.Errorf("the opening of the home page lacks %q", part)
		}
	}
	for _, word := range []string{"mapa", "Recife", "Porto Alegre", `class="live"`, `id="answer"`} {
		if strings.Contains(home[opening:demos], word) {
			t.Errorf("the opening of the home page has %q", word)
		}
	}
	if strings.Count(home[opening:demos], `<p class="who">`) != 2 {
		t.Errorf("the opening of the home page has %d lines on who he is, want 2", strings.Count(home[opening:demos], `<p class="who">`))
	}
	// The demonstrations come in two areas. The maps say why there is no
	// database, show what the server answered when the page opened, and
	// list their pages; what the server answered about itself is an area
	// apart. There was a third, of what is made with hardware, with a
	// tracker for a car that was being made: it was taken out of the page.
	maps, observability, end := strings.Index(home, `<div class="area" id="mapas">`), strings.Index(home, `<div class="area" id="observabilidade">`), strings.Index(home, `<section id="experiencia">`)
	if maps < demos || observability < maps || end < observability {
		t.Fatalf("the demonstrations are not the maps and the observability, in that order: at %d, %d, %d, %d", demos, maps, observability, end)
	}
	if strings.Count(home[demos:end], `<div class="area"`) != 2 {
		t.Errorf("%d areas of demonstrations, want two", strings.Count(home[demos:end], `<div class="area"`))
	}
	for _, gone := range []string{`id="hardware"`, "<h3>Hardware</h3>", "Rastreador", "OBD2", `<span class="title">`} {
		if strings.Contains(home, gone) {
			t.Errorf("the home page still has %q", gone)
		}
	}
	for _, c := range []struct {
		name     string
		area     string
		has, not []string
	}{
		{"the maps", home[maps:observability], []string{"<h3>Mapas</h3>", "Tudo aqui roda sem banco de dados.", "é um serviço a menos para pagar e manter, e a velocidade não sofre.", `<div class="live"`, `id="answer"`, `id="por-que-porto-alegre"`, `<p id="como-funciona">Por dentro: `,
			`href="/painel/pontos-de-interesse/"`, `href="/painel/rota/"`, `href="/painel/na-rota/"`, `href="/painel/ruas/"`, `href="/painel/paradas/"`, `href="/painel/onibus/"`, `href="/painel/construcoes/"`, `href="` + gameAddress + `"`},
			[]string{"/observabilidade/", "Rastreador"}},
		{"the observability", home[observability:end], []string{"<h3>Observabilidade</h3>", `<a class="title" href="/observabilidade/">O servidor ao vivo</a>`, `<span class="state ready">Pronta</span>`}, []string{"/painel/", "Rastreador", gameAddress + `"`}},
	} {
		if strings.Count(c.area, `<ul class="demos">`) != 1 {
			t.Errorf("%s: %d lists, want one", c.name, strings.Count(c.area, `<ul class="demos">`))
		}
		for _, part := range c.has {
			if !strings.Contains(c.area, part) {
				t.Errorf("the area of %s lacks %q", c.name, part)
			}
		}
		for _, part := range c.not {
			if strings.Contains(c.area, part) {
				t.Errorf("the area of %s has %q, which is of another", c.name, part)
			}
		}
	}
	// How it is done, under why there is no database and before what the
	// server answered: what the README of the project says, and no more.
	// The same address as the opening gives leads to the rest.
	how := strings.Index(home, `<p id="como-funciona">`)
	if how < maps || how > strings.Index(home, `<div class="live"`) || how < strings.Index(home, "Tudo aqui roda sem banco de dados.") {
		t.Fatalf("how it is done is not between why there is no database and what the server answered: at %d", how)
	}
	inside := home[how : how+strings.Index(home[how:], "</p>")]
	for _, part := range []string{"os arquivos do mapa são mapeados em memória, só para leitura", "o programa não aloca nada para os dados", "o mapa é dividido numa grade de células", "um índice ordenado por célula leva aos candidatos por busca binária",
		"uma consulta lê só as células sob a área pedida, e não o mapa inteiro", "As rotas usam o algoritmo de Dijkstra sobre o tempo de viagem, com custo para as conversões", "Tudo só com a biblioteca padrão do Go",
		`<a href="` + code + `">repositório deste site</a>`} {
		if !strings.Contains(inside, part) {
			t.Errorf("how it is done lacks %q", part)
		}
	}
	for _, other := range []string{"R-tree", "geohash", "A*", "hierarquia", "cache", "o tamanho do país"} {
		if strings.Contains(inside, other) {
			t.Errorf("how it is done has %q, which is not how it is done", other)
		}
	}
	if strings.Count(home, `href="`+code+`"`) != 2 || strings.Count(home, `href="https://github.com/helmutkemper"`) != 1 || strings.Index(home, `href="https://github.com/helmutkemper"`) < strings.Index(home, `<section id="contato">`) {
		t.Errorf("the home page leads to the code of the site %d times and to his page at GitHub %d times; want 2, and 1 among the ways to reach him", strings.Count(home, `href="`+code+`"`), strings.Count(home, `href="https://github.com/helmutkemper"`))
	}
	if strings.Count(home[demos:end], "<li>") != 9 || strings.Count(home[maps:observability], "<li>") != 8 || strings.Count(home, `<div class="area"`) != 2 {
		t.Errorf("the home page lists %d demonstrations, %d of them of maps, in %d areas; want 9, 8 and 2", strings.Count(home[demos:end], "<li>"), strings.Count(home[maps:observability], "<li>"), strings.Count(home, `<div class="area"`))
	}
	for _, part := range []string{"<title>Helmut Kemper, desenvolvedor de software</title>", `<meta name="description" content="Helmut Kemper: 25 anos fazendo software rápido e barato de manter. Desenvolvedor, hoje principalmente em Go.`,
		`<meta property="og:title" content="Helmut Kemper, desenvolvedor de software">`, `<meta property="og:description" content="25 anos fazendo software rápido e barato de manter.`, `<meta property="og:type" content="website">`} {
		if !strings.Contains(home[:opening], part) {
			t.Errorf("the head of the home page lacks %q", part)
		}
	}
	if strings.Count(home, "<h1>") != 1 || strings.Contains(home, "programador") || strings.Contains(home, "cerca de 25 anos") {
		t.Error("the home page has more than one headline, or still says what the opening now says in another way")
	}
	// After the demonstrations, the experience: the technologies by name, to
	// be found at a glance, then four problems he solved, as he tells them,
	// and then where the work was done, from the most recent, as the profile
	// at LinkedIn tells it.
	numbers := strings.Index(home, `<section id="numeros">`)
	if numbers < end {
		t.Fatalf("the experience is not between the demonstrations and the numbers: at %d, %d", end, numbers)
	}
	experience := home[end:numbers]
	words, solved, jobs := strings.Index(experience, `<ul class="stack">`), strings.Index(experience, `<ul class="cases">`), strings.Index(experience, `<ol class="jobs" reversed>`)
	if words < 0 || solved < words || jobs < solved {
		t.Fatalf("the experience is not the technologies, the problems and then the work: at %d, %d, %d", words, solved, jobs)
	}
	var stack []string
	for _, item := range strings.Split(experience[words:words+strings.Index(experience[words:], "</ul>")], "<li>")[1:] {
		stack = append(stack, item[:strings.Index(item, "</li>")])
	}
	if strings.Join(stack, ", ") != "Go, C/C++, Microsserviços, Teste de caos, NATS, gRPC, Docker, ESP32" || !strings.Contains(experience, "<h2>Experiência</h2>") ||
		!strings.Contains(experience, `<p class="lead">As tecnologias com que trabalho, e onde trabalhei.</p>`) {
		t.Errorf("the experience: %q, in\n%s", stack, experience)
	}
	// What follows a mark in a piece of the page, up to the next tag.
	part := func(item, open string) string {
		at := strings.Index(item, open)
		if at < 0 {
			return "?"
		}
		return item[at+len(open) : at+len(open)+strings.Index(item[at+len(open):], "<")]
	}
	// The problems: each with a name and the place it was at, under a
	// heading of their own, and the places of work under another. The second
	// leads to the picture he keeps of it and to the page of this site that
	// answers a like question, and the last to the tool it names. No figure
	// is in them: none was measured.
	cases := experience[solved : solved+strings.Index(experience[solved:], "</ul>")]
	var told []string
	for _, item := range strings.Split(cases, "<li>")[1:] {
		told = append(told, part(item, `<p class="case">`)+" | "+part(item, `<p class="where">`))
	}
	if want := []string{
		"Falhas achadas antes de chegar à produção | Ahgora Sistemas",
		"Mapas para um sistema que não aceitava mapas | Ahgora Sistemas",
		"Um sistema lento, medido e refeito por partes | TradersClub",
		"Banco de dados testado fora da produção | Certsys Tecnologia da Informação, alocado num banco",
	}; strings.Join(told, "\n") != strings.Join(want, "\n") {
		t.Errorf("the problems:\n%s\nwant:\n%s", strings.Join(told, "\n"), strings.Join(want, "\n"))
	}
	for _, said := range []string{"Criei um sistema de teste de caos que roda os microsserviços no computador de quem desenvolve, com dados simulados, e provoca as falhas antes de o projeto subir para os servidores.",
		"os computadores de desenvolvimento tinham pouca memória e pouco disco", "Era preciso um relógio de ponto para motoristas de caminhão", "Escrevi em Go as funções de mapa.",
		`<a href="https://github.com/helmutkemper/geoImages/blob/master/IMG-6235.JPG">uma imagem dele</a>`, `A demonstração <a href="/painel/na-rota/">Na rota</a>, deste site, responde a uma pergunta parecida.`,
		"Medi o código por partes, com benchmarks, para achar as mais lentas, e a refatoração começou pelas mais críticas.", `Levei para o projeto o <a href="https://github.com/XiaoMi/soar">SOAR</a>, a ferramenta de código aberto da Xiaomi para otimizar consultas SQL no MySQL, rodando offline, para testar`} {
		if !strings.Contains(cases, said) {
			t.Errorf("the problems lack %q", said)
		}
	}
	if strings.Count(cases, "<a ") != 3 || strings.ContainsAny(strings.ReplaceAll(cases, "IMG-6235.JPG", ""), "0123456789%") || strings.Contains(cases, " vezes") {
		t.Errorf("the problems have %d links, want 3, or a figure, and none was measured", strings.Count(cases, "<a "))
	}
	if first, second := strings.Index(experience, "<h3>Problemas que resolvi</h3>"), strings.Index(experience, "<h3>Onde trabalhei</h3>"); first < words || first > solved || second < solved || second > jobs || strings.Count(experience, "<h3>") != 2 {
		t.Errorf("the experience has %d headings; want that of the problems before them and that of the places of work before them: at %d, %d", strings.Count(experience, "<h3>"), first, second)
	}
	// Each place of work: when, what he was there, and where. In the order
	// of the profile, which is that of time, backwards.
	var worked []string
	for _, item := range strings.Split(experience[jobs:], "<li>")[1:] {
		worked = append(worked, part(item, `<span class="when">`)+" | "+part(item, `<p class="role">`)+" | "+part(item, `<p class="where">`))
	}
	if want := []string{
		"set. 2023 a mar. 2026 | Desenvolvedor Go | CI&amp;T, Florianópolis",
		"out. 2020 a jul. 2022 | Especialista em Go | TradersClub",
		"mar. 2020 a dez. 2020 | Especialista sênior em Go | Certsys Tecnologia da Informação, São Paulo",
		"set. 2016 a fev. 2020 | Desenvolvedor sênior | Ahgora Sistemas, Florianópolis",
		"out. 2015 a set. 2016 | Desenvolvedor sênior | Overalt Tecnologia, Recife",
		"fev. 2014 a out. 2014 | Desenvolvedor PHP sênior | TOHTT Serviços de Tecnologia, Recife",
		"out. 2012 a fev. 2014 | Desenvolvedor NoSQL | Mobic",
		"fev. 2009 a set. 2009 | Desenvolvedor Flash AS3 | Educandus",
		"dez. 2007 a jan. 2009 | Desenvolvedor PHP | Casullo Agência Digital",
	}; strings.Join(worked, "\n") != strings.Join(want, "\n") {
		t.Errorf("the places of work:\n%s\nwant:\n%s", strings.Join(worked, "\n"), strings.Join(want, "\n"))
	}
	if strings.Count(experience, "Líder técnico.") != 4 || !strings.Contains(experience, "fui promovido a especialista depois de mostrar como melhorar o desempenho dos servidores") ||
		!strings.Contains(experience, "Era responsável por gerenciar a equipe") {
		t.Error("the experience does not say where he led, or what the profile says of two of the places")
	}
	if !strings.Contains(experience, `Formação: Instituto Federal de Educação, Ciência e Tecnologia de Pernambuco (IFPE). Publicação: Telemetria Veicular em Tempo Real com Arduino. O mesmo histórico está no <a href="`+profile+`">LinkedIn</a>.`) {
		t.Error("the experience does not end with the schooling, the publication and where the same history is")
	}
	// The profile is at the address the profile itself gives, in the three
	// places that lead to it; and nothing of how to reach him otherwise,
	// which is his to give.
	if strings.Count(home, `href="`+profile+`"`) != 3 || strings.Count(home, "linkedin.com/in/") != 3 {
		t.Errorf("the home page leads to the profile %d times, and to LinkedIn %d times; want 3 and 3", strings.Count(home, `href="`+profile+`"`), strings.Count(home, "linkedin.com/in/"))
	}
	for _, private := range []string{"@gmail", "mailto:", "tel:", "(Mobile)"} {
		if strings.Contains(home, private) {
			t.Errorf("the home page has %q, which the profile has and the site is not to have", private)
		}
	}
	// Why the site holds only the South is said by the size of the machine,
	// and by nothing of who pays for it or why.
	why := home[strings.Index(home, `id="por-que-porto-alegre"`):]
	why = why[:strings.Index(why, "</p>")]
	if !strings.Contains(why, "O site guarda só o mapa do Sul do Brasil, que é bem menor que o do país inteiro: assim ele cabe numa máquina pequena e barata. O programa é o mesmo com o Brasil todo") {
		t.Errorf("why only the South: %s", why)
	}
	for _, gone := range []string{"procuro emprego", "desempreg"} {
		if strings.Contains(home, gone) {
			t.Errorf("the home page still has %q", gone)
		}
	}
	for _, gone := range []string{"custo", "emprego", "vaga"} {
		if strings.Contains(why, gone) {
			t.Errorf("why only the South still has %q", gone)
		}
	}
	if !strings.Contains(home, `<a href="#experiencia">Experiência</a>`) {
		t.Error("the links at the top do not lead to the experience")
	}
	for _, gone := range []string{"Como trabalho", "#trabalho", "TradesClub", "30 vezes", "AWS", "Começo por entender"} {
		if strings.Contains(home, gone) {
			t.Errorf("the home page still has %q", gone)
		}
	}
	// The page of the strip is not in the list of the home page for now. It
	// is still a page of the site, at its address.
	if status, strip := get(t, site, "GET", "/painel/faixa/"); status != http.StatusOK || !strings.Contains(strip, "'/painel/faixa/': { title: 'Faixa'") {
		t.Errorf("the page of the strip, which the home page does not list: status %d", status)
	}
	// Nor is the page of the roads a car can use, which is there for the
	// game that is to come: a page of the site, at its address.
	if status, roads := get(t, site, "GET", "/painel/malha/"); status != http.StatusOK || !strings.Contains(roads, "'/painel/malha/': { title: 'Malha de ruas', shows: ['roads.nearby']") || strings.Contains(home, "/painel/malha/") {
		t.Errorf("the page of the roads, which the home page does not list: status %d, listed: %v", status, strings.Contains(home, "/painel/malha/"))
	}
	// The page of the buildings is listed, as a demonstration that is ready.
	if status, buildings := get(t, site, "GET", "/painel/construcoes/"); status != http.StatusOK || !strings.Contains(buildings, "'/painel/construcoes/': { title: 'Construções', shows: ['buildings.nearby']") ||
		!strings.Contains(home, `<a class="title" href="/painel/construcoes/">Construções</a>`) {
		t.Errorf("the page of the buildings, which the home page lists: status %d, listed: %v", status, strings.Contains(home, "/painel/construcoes/"))
	}
	for _, loaded := range []string{`src="http`, `src="//`, `url(http`, `rel="stylesheet" href="http`, `@import`} {
		if strings.Contains(home, loaded) {
			t.Errorf("the home page loads something from another machine: %s", loaded)
		}
	}

	// The panel of the API, at its own address, with or without the last
	// slash, and what it asks: the endpoints under /v1, which package api
	// tests one by one. Here, only that they are part of the site.
	status, panel := get(t, site, "GET", "/painel/")
	if status != http.StatusOK || !strings.Contains(panel, "maplibregl.Map") || !strings.Contains(panel, "/v1/categories") || !strings.Contains(panel, "/v1/places/nearby") ||
		!strings.Contains(panel, "/v1/routes") || !strings.Contains(panel, "/v1/streets/search") || !strings.Contains(panel, "/v1/roads/nearby") || !strings.Contains(panel, "/v1/buildings/nearby") || !strings.Contains(panel, "/v1/transit/connections") || !strings.Contains(panel, "/v1/dataset") ||
		!strings.Contains(panel, `href="/assets/site.css"`) || strings.Contains(panel, "/api/") {
		t.Errorf("panel: status %d, %d bytes", status, len(panel))
	}
	// Every address of the panel is the same file, with or without the last
	// slash, and the file knows what to show at each: its table of pages
	// names them all. No page links to the first, which shows everything.
	for _, address := range panelPages {
		if status, body := get(t, site, "GET", address); status != http.StatusOK || body != panel || !strings.Contains(panel, "'"+address+"': {") {
			t.Errorf("%s: status %d, %d bytes, in the table of pages: %v", address, status, len(body), strings.Contains(panel, "'"+address+"': {"))
		}
		bare := request(site, strings.TrimSuffix(address, "/"))
		if bare.Code != http.StatusMovedPermanently || bare.Header().Get("Location") != address {
			t.Errorf("%s without the slash: status %d, to %q", address, bare.Code, bare.Header().Get("Location"))
		}
	}
	if len(panelPages) != 10 || panelPages[0] != "/painel/" || strings.Count(panel, "'/painel/") != len(panelPages)+1 {
		t.Errorf("the pages of the panel: %v, and %d addresses in its table", panelPages, strings.Count(panel, "'/painel/"))
	}
	// The driving game, at its address, with or without the last slash. It
	// asks two endpoints, for the roads and for the buildings around the
	// car, and draws the map as the panel does: told the same style.
	status, game := get(t, site, "GET", gameAddress)
	if status != http.StatusOK || !strings.Contains(game, "<h1>Dirigir pelo mapa</h1>") || !strings.Contains(game, `<canvas id="view" width="400" height="225"`) ||
		!strings.Contains(game, "'/v1/roads/nearby?lat='") || !strings.Contains(game, "'/v1/buildings/nearby?lat='") ||
		strings.Count(game, "/v1/") != strings.Count(game, "/v1/roads/nearby")+strings.Count(game, "/v1/buildings/nearby") || !strings.Contains(game, `href="/assets/site.css"`) ||
		!strings.Contains(game, "// world:start") || !strings.Contains(game, "// world:end") ||
		!strings.Contains(game, `<button type="button" id="gas">Acelerar</button>`) || !strings.Contains(game, `id="steer-left"`) || !strings.Contains(game, `id="steer-right"`) ||
		!strings.Contains(game, `id="map-open" aria-label="Abrir o mapa para mudar de lugar"`) || !strings.Contains(game, `id="map-go">Dirigir aqui</button>`) || !strings.Contains(game, `id="map-back">Voltar</button>`) {
		t.Errorf("the game: status %d, %d bytes", status, len(game))
	}
	if strings.Count(game, "http") != 1 || !strings.Contains(game, "style: '"+onlineStyle+"'") || strings.Contains(game, styleMark) || strings.Contains(game, onlineMark) ||
		!strings.Contains(game, `const onlineTiles = "";`) {
		t.Error("the game without tiles should name the public style and no other address")
	}
	if bare := request(site, strings.TrimSuffix(gameAddress, "/")); bare.Code != http.StatusMovedPermanently || bare.Header().Get("Location") != gameAddress {
		t.Errorf("the game without the slash: status %d, to %q", bare.Code, bare.Header().Get("Location"))
	}
	// The home page lists it, as something that is being made, the last of
	// the maps; the panel does not know of it.
	listed, after := strings.Index(home, `<a class="title" href="`+gameAddress+`">Dirigir pelo mapa</a>`), strings.Index(home, `<div class="area" id="observabilidade">`)
	if listed < 0 || after < listed || listed < strings.Index(home, `href="/painel/onibus/"`) ||
		!strings.Contains(home[listed:after], `<span class="state">Em desenvolvimento</span>`) || strings.Contains(panel, gameAddress) {
		t.Error("the game should be in the list of the home page, as being made, after the demonstrations of the maps that are ready")
	}
	// Without a file of tiles, the only thing the page asks of another
	// machine is the public style of the map.
	if strings.Count(panel, "http") != 1 || !strings.Contains(panel, "style: '"+onlineStyle+"'") || strings.Contains(panel, styleMark) ||
		!strings.Contains(panel, `const onlineTiles = "";`) {
		t.Error("the panel without tiles should name the public style and no other address")
	}
	// An address for the tiles a file lacks is of no use without the file.
	if alone := request(siteWithTiles(t, nil, "https://tiles.example/{z}/{x}/{y}.mvt"), "/painel/").Body.String(); alone != panel {
		t.Error("without a file of tiles, the address of tiles on the internet should change nothing")
	}
	if status, body := get(t, site, "GET", "/v1/categories"); status != http.StatusOK || !strings.HasPrefix(body, `{"meta":{},"data":[{"id":"atm",`) {
		t.Errorf("/v1/categories: status %d, %s", status, body)
	}
	// The cash machine and the bank of this map, by category.
	if status, body := get(t, site, "GET", "/v1/places/nearby?lat=-8&lon=-34.9&categories=atm,bank"); status != http.StatusOK ||
		!strings.Contains(body, `"id":"n3","name":"Banco do Brasil","category":"atm"`) || !strings.Contains(body, `"id":"n5","name":"","category":"bank"`) {
		t.Errorf("/v1/places/nearby: status %d, %s", status, body)
	}
	// The one street of this map, from end to end, and a point with no street near it.
	if status, body := get(t, site, "GET", "/v1/routes?from_lat=-8.0&from_lon=-34.9&to_lat=-8.0&to_lon=-34.894"); status != http.StatusOK ||
		!strings.HasPrefix(body, `{"meta":{},"data":[{"mode":"car","meters":66`) || !strings.Contains(body, `"steps":[{"name":"Rua Um","meters":66`) ||
		!strings.HasSuffix(body, `"line":[[-34.9,-8],[-34.894,-8]]}]}`) {
		t.Errorf("/v1/routes: status %d, %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/routes?from_lat=-8.0&from_lon=-34.9&to_lat=-8.2&to_lon=-34.9"); status != http.StatusUnprocessableEntity ||
		!strings.HasPrefix(body, `{"meta":{"error":{"code":"no_street_near_to",`) || !strings.HasSuffix(body, `"data":[]}`) {
		t.Errorf("/v1/routes with no street at the end: status %d, %s", status, body)
	}
	// The bus stop and the bus line of this map, and what the server holds.
	if status, body := get(t, site, "GET", "/v1/transit/stops/nearby?lat=-8&lon=-34.9"); status != http.StatusOK || !strings.Contains(body, `{"stop":{"id":"n4","name":"Parada `) {
		t.Errorf("/v1/transit/stops/nearby: status %d, %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/transit/lines/nearby?lat=-8&lon=-34.9"); status != http.StatusOK ||
		body != `{"meta":{},"data":[{"id":"r100","ref":"042","name":"Centro - Praia","network":""}]}` {
		t.Errorf("/v1/transit/lines/nearby: status %d, %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/transit/lines/path?id=r100"); status != http.StatusOK || !strings.HasSuffix(body, `"line":[[-34.9,-8],[-34.894,-8]]}]}`) {
		t.Errorf("/v1/transit/lines/path: status %d, %s", status, body)
	}
	// The street again, by its name typed with a wrong letter.
	if status, body := get(t, site, "GET", "/v1/streets/search?name=ruo+um&south=-8.01&west=-34.91&north=-7.99&east=-34.89"); status != http.StatusOK ||
		body != `{"meta":{},"data":[{"street":{"name":"Rua Um","stretches":[{"meters":661,"line":[[-34.9,-8],[-34.894,-8]]}]},"typos":1}]}` {
		t.Errorf("/v1/streets/search: status %d, %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/transit/connections?from_lat=-8&from_lon=-34.9&to_lat=-8&to_lon=-34.894"); status != http.StatusOK ||
		body != `{"meta":{},"data":[{"transitLine":{"id":"r100","ref":"042","name":"Centro - Praia","network":""},"direction":"both"}]}` {
		t.Errorf("/v1/transit/connections: status %d, %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/dataset"); status != http.StatusOK || !strings.Contains(body, `"nodes":5,"ways":1,"relations":1,"places":2,"transitLines":1}]}`) {
		t.Errorf("/v1/dataset: status %d, %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/metrics/requests"); status != http.StatusOK ||
		!strings.HasPrefix(body, `{"meta":{},"data":[{"endpoint":{"method":"GET","path":"/v1/categories"},"since":"`) || !strings.Contains(body, `"requests":2,"clientErrors":1,`) {
		t.Errorf("/v1/metrics/requests: status %d, %s", status, body)
	}
	// The same requests, in the quarter of an hour of the last day they were
	// answered in: at least one span has some, and what asks about the server
	// is not among them. The address this had when it was an hour, minute by
	// minute, is none now.
	if status, body := get(t, site, "GET", "/v1/metrics/day"); status != http.StatusOK || !strings.HasPrefix(body, `{"meta":{},"data":[{"from":"`) ||
		!regexp.MustCompile(`:(00|15|30|45):00Z","until":"[0-9T:-]+:(00|15|30|45):00Z","requests":`).MatchString(body) || !regexp.MustCompile(`"requests":[1-9]`).MatchString(body) ||
		strings.Count(body, `"clientErrors":0,`) == strings.Count(body, `"clientErrors":`) {
		t.Errorf("/v1/metrics/day: status %d, %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/metrics/minutes"); status != http.StatusNotFound {
		t.Errorf("/v1/metrics/minutes: status %d, want 404: %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/metrics/storage"); status != http.StatusOK ||
		!strings.HasPrefix(body, `{"meta":{},"data":[{"file":"nodes.coord","kind":"store","bytes":`) || !strings.Contains(body, `{"file":"near.streets","kind":"index","bytes":`) {
		t.Errorf("/v1/metrics/storage: status %d, %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/metrics/volume"); status != http.StatusOK || !strings.HasPrefix(body, `{"meta":{},"data":[`) ||
		(runtime.GOOS == "linux" && !strings.HasPrefix(body, `{"meta":{},"data":[{"bytes":`)) {
		t.Errorf("/v1/metrics/volume: status %d, %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/metrics/process"); status != http.StatusOK || !strings.HasPrefix(body, `{"meta":{},"data":[{"since":"`) || !strings.Contains(body, `"heapBytes":`) {
		t.Errorf("/v1/metrics/process: status %d, %s", status, body)
	}
	if status, body := get(t, site, "GET", "/v1/nothing"); status != http.StatusNotFound || !strings.Contains(body, `"code":"not_found"`) {
		t.Errorf("/v1/nothing: status %d, %s", status, body)
	}

	// Nothing but the pages and the questions is served: the page of the map
	// and the two endpoints from before /v1 are gone. A path with ".." in it
	// is first sent to its cleaned form, with a redirect whose number changed
	// between versions of Go; what matters is where it ends: nowhere.
	for _, address := range []string{"/index.html", "/home.html", "/map.html", "/panel.html", "/mapa", "/mapa/", "/painel/x", "/painel/pontos-de-interesse/x", "/painel/nada/", "/pontos-de-interesse/", "/rota/", "/faixa/", "/na-rota/", "/paradas/", "/onibus/", "/api", "/api/facts", "/api/answer?lat=-8&lon=-34.9", "/../etc/passwd", "/etc/passwd", "/v1"} {
		recorder := httptest.NewRecorder()
		site.ServeHTTP(recorder, httptest.NewRequest("GET", address, nil))
		for hops := 0; recorder.Code >= 300 && recorder.Code < 400 && hops < 3; hops++ {
			next := recorder.Header().Get("Location")
			recorder = httptest.NewRecorder()
			site.ServeHTTP(recorder, httptest.NewRequest("GET", next, nil))
		}
		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s: ends with status %d, want 404", address, recorder.Code)
		}
	}
	if status, _ := get(t, site, "POST", "/painel/"); status != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", status)
	}
}

// The page of what the endpoints answered: at its own address, linked from
// the home page, asking one endpoint and nothing of any other machine. It
// has no map, and takes nothing from the panel.
func TestObservabilityPage(t *testing.T) {
	site := site(t)
	status, page := get(t, site, "GET", "/observabilidade/")
	if status != http.StatusOK || !strings.Contains(page, "<h1>Observabilidade</h1>") || !strings.Contains(page, "'/v1/metrics/requests'") ||
		!strings.Contains(page, `href="/assets/site.css"`) || !strings.Contains(page, "Retorno json") ||
		strings.Contains(page, "maplibre") || strings.Contains(page, "pmtiles") || strings.Contains(page, "http") || strings.Contains(page, "/api/") {
		t.Errorf("the page: status %d, %d bytes", status, len(page))
	}
	for _, loaded := range []string{`src="`, `url(`, `@import`, "import(", "XMLHttpRequest", "WebSocket", "EventSource"} {
		if strings.Contains(page, loaded) {
			t.Errorf("the page loads something it should not: %s", loaded)
		}
	}
	// The only things it asks are its seven endpoints. The names it has for
	// the questions of the server are a list of addresses, and ask nothing.
	listed, put := strings.Index(page, "const questionNames = {"), strings.Index(page, "const put = ")
	if listed < 0 || put < listed {
		t.Fatalf("the page has no list of the names of the questions: at %d, before %d", listed, put)
	}
	nameList, asking := page[listed:put], page[:listed]+page[put:]
	asked := 0
	for _, endpoint := range []string{"/v1/metrics/requests", "/v1/metrics/day", "/v1/metrics/pages", "/v1/metrics/storage", "/v1/metrics/volume", "/v1/metrics/process", "/v1/metrics/limits"} {
		if !strings.Contains(asking, "'"+endpoint+"'") {
			t.Errorf("the page does not ask %s", endpoint)
		}
		asked += strings.Count(asking, endpoint)
	}
	if strings.Count(page, "fetch(") != 1 || strings.Count(asking, "/v1/") != asked || strings.Contains(nameList, "fetch") {
		t.Errorf("the page asks for more than its endpoints")
	}
	// Its charts are of the last day, a quarter of an hour at a time, and say
	// that the page itself, left open, is not in them. They are read again
	// every half minute, not every few seconds: a span is long, and whoever
	// leaves the page open is not to be sent the whole day again and again.
	for _, part := range []string{"<h2>As últimas 24 horas</h2>", "As consultas da API a cada 15 minutos das últimas 24 horas. Esta página aberta não entra na conta: os endpoints de métricas, que ela lê sem parar, ficam fora, senão ela mediria a si mesma.",
		`<div class="day" id="day" tabindex="0" role="group" aria-label="Gráficos das últimas 24 horas. Com as setas para a esquerda e para a direita, um intervalo de 15 minutos de cada vez.">`,
		`<span id="requests-title">Pedidos a cada 15 minutos</span>`, `<figcaption id="sent-title">Enviado a cada 15 minutos</figcaption>`, `<th scope="col">Intervalo</th>`, `<tbody id="spans"></tbody>`, `<pre id="raw-day"></pre>`,
		`<a href="/v1/metrics/day">/v1/metrics/day</a>`, "Só as últimas 24 horas são guardadas, na memória: elas voltam a zero quando o servidor reinicia. Os gráficos são lidos de novo a cada meio minuto.",
		"const storageEvery = 30000;", "setInterval(() => { if (awake()) { readDay(); readStorage(); } }, storageEvery);", "setInterval(() => { if (awake()) { readPages(); readLimits(); } }, limitsEvery);"} {
		if !strings.Contains(page, part) {
			t.Errorf("the page lacks %q", part)
		}
	}
	for _, gone := range []string{"última hora", "Pedidos por minuto", "Enviado por minuto", "/v1/metrics/minutes", "raw-minutes", `id="hour"`, "um minuto de cada vez"} {
		if strings.Contains(page, gone) {
			t.Errorf("the page still has %q, of when its charts were of an hour", gone)
		}
	}
	// Before the endpoints come the pages that were opened, which is how
	// whoever is not a programmer thinks of a site: a table with a line for
	// each, this page apart, and the robots apart.
	opened, byEndpoint := strings.Index(page, "<h2>Páginas abertas</h2>"), strings.Index(page, "<h2>Por consulta</h2>")
	if opened < 0 || opened > byEndpoint {
		t.Fatalf("the pages that were opened do not come before the endpoints: at %d and %d", opened, byEndpoint)
	}
	for _, part := range []string{"Quantas vezes cada página do site foi aberta desde que o servidor subiu, e quando foi a última.", `<table class="opened">`,
		`<th scope="col">Página</th>`, `<th scope="col">Aberturas</th>`, `<th scope="col">Última vez</th>`, `<tbody id="pages"></tbody>`, `<td id="pages-total"></td><td id="pages-last"></td>`,
		`<p class="note" id="pages-own">Esta página fica fora da tabela e do total.</p>`, "Uma abertura é uma entrega da página pelo servidor: recarregar conta de novo, e o que a página pede sozinha depois de aberta não conta.",
		`Os robôs que percorrem a internet e dizem que são robôs são contados à parte: <span id="pages-robots">…</span> até agora.`, "Só os totais são guardados, na memória: nada sobre quem abriu.",
		`<a href="/v1/metrics/pages">/v1/metrics/pages</a>`, `<pre id="raw-pages"></pre>`, "const ownPage = '" + observabilityAddress + "';"} {
		if strings.Count(page, part) != 1 {
			t.Errorf("the page lacks %q, or has it more than once", part)
		}
	}
	// Each page of the site has the name it has on the site: those of the
	// panel are the titles the panel gives them, and the game its heading.
	titles := regexp.MustCompile(`'(/painel/[a-z-]*/?)': \{ title: '([^']+)'`).FindAllStringSubmatch(string(panelPage), -1)
	if len(titles) != len(panelPages) {
		t.Fatalf("the panel names %d of its pages, of %d", len(titles), len(panelPages))
	}
	names := map[string]string{"/": "Página inicial"}
	for _, title := range titles {
		names[title[1]] = title[2]
	}
	heading := regexp.MustCompile(`<h1>([^<]+)</h1>`).FindStringSubmatch(string(gamePage))
	if heading == nil {
		t.Fatal("the game has no heading")
	}
	names[gameAddress] = heading[1]
	for _, address := range append(append([]string{"/"}, panelPages...), gameAddress) {
		if names[address] == "" || !strings.Contains(page, "  '"+address+"': '"+names[address]+"',\n") {
			t.Errorf("the page does not call %s %q", address, names[address])
		}
	}
	if strings.Count(page[strings.Index(page, "const pageNames = {"):strings.Index(page, "const ownPage")], "': '") != len(panelPages)+2 {
		t.Errorf("the page names pages that the site does not have")
	}
	// What the page itself asks, every few seconds while it is open, is in
	// a table of its own, folded, under that of the questions about the map,
	// and in none of the totals: left open, the page changes no number that
	// tells whether the site is being used.
	questions, own := strings.Index(page, `<tbody id="rows" role="rowgroup"></tbody>`), strings.Index(page, `<tbody id="rows-own" role="rowgroup"></tbody>`)
	if questions < byEndpoint || own < questions {
		t.Fatalf("the table of what the page asks does not come after that of the questions about the map: at %d and %d", questions, own)
	}
	for _, part := range []string{"Uma linha para cada consulta ao mapa, pelo nome que ela tem no site e, embaixo, o endereço que a responde.", "O que esta página pede para se manter atualizada fica à parte, fora do total: deixá-la aberta não muda estes números.",
		`<details class="same own">`, `<summary>O que esta página pede ao servidor, fora do total: <span id="own-count">…</span></summary>`, `<table class="answered own" role="table">`,
		`<th scope="row" role="rowheader">Total desta página</th>`, `id="own-requests"`, `id="own-client"`, `id="own-server"`, `id="own-sent"`, `id="own-received"`,
		"document.getElementById(own.has(name) ? 'rows-own' : 'rows').append(line);", "const into = own.has(item.endpoint.method + ' ' + item.endpoint.path) ? mine : sum;"} {
		if strings.Count(page, part) != 1 {
			t.Errorf("the page lacks %q, or has it more than once", part)
		}
	}
	// Each question is called by the name it has on the site, with its
	// address under the name. One that a page of the panel shows by itself
	// has the title of that page, and leads to it.
	described := map[string]string{}
	for _, one := range regexp.MustCompile(`\{ id: '([a-z.]+)', title: '[^']+', method: '([A-Z]+)', path: '([^']+)'`).FindAllStringSubmatch(string(panelPage), -1) {
		described[one[1]] = one[2] + " " + one[3]
	}
	shown := regexp.MustCompile(`'(/painel/[a-z-]+/)': \{ title: '([^']+)', shows: \['([a-z.]+)'\]`).FindAllStringSubmatch(string(panelPage), -1)
	if len(shown) != len(panelPages)-1 {
		t.Fatalf("%d pages of the panel show one question each, of %d", len(shown), len(panelPages)-1)
	}
	for _, one := range shown {
		question := described[one[3]]
		if question == "" || !strings.Contains(nameList, "  '"+question+"': ['"+one[2]+"', '"+one[1]+"'],\n") {
			t.Errorf("the page does not call %q %q, leading to %s", question, one[2], one[1])
		}
	}
	// And every question the server has, about the map or about itself, has
	// a name here, and nothing else has one.
	status, body := get(t, site, "GET", "/v1/metrics/requests")
	var told struct {
		Data []struct {
			Endpoint struct {
				Method string `json:"method"`
				Path   string `json:"path"`
			} `json:"endpoint"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &told); status != http.StatusOK || err != nil {
		t.Fatalf("/v1/metrics/requests: status %d, %v", status, err)
	}
	served := 0
	for _, one := range told.Data {
		if one.Endpoint.Method == "" {
			continue
		}
		served++
		if !regexp.MustCompile(`(?m)^  '` + regexp.QuoteMeta(one.Endpoint.Method+" "+one.Endpoint.Path) + `': \['[^']+'(, '/painel/[a-z-]+/')?\],$`).MatchString(nameList) {
			t.Errorf("the page has no name for %s %s", one.Endpoint.Method, one.Endpoint.Path)
		}
	}
	if named := strings.Count(nameList, "': ['"); served != 20 || named != served {
		t.Errorf("the page names %d questions, and the server has %d, want 20", named, served)
	}
	for _, part := range []string{"const [called, shownAt] = questionNames[name] || [];", "head.className = 'named';", ".answered tbody th .name, .answered tbody th .address { display: block; }"} {
		if strings.Count(page, part) != 1 {
			t.Errorf("the page lacks %q, or has it more than once", part)
		}
	}
	// The totals at the top and at the foot of the first table are written
	// from the sum of the questions about the map alone.
	for _, written := range []string{"put('foot-requests', number(sum.requests));", "put('total-requests', number(sum.requests));", "put('total-errors', number(sum.client + sum.server));",
		"put('total-sent', bytes(sum.sent));", "put('total-received', bytes(sum.received));", "put('own-requests', number(mine.requests));"} {
		if !strings.Contains(page, written) {
			t.Errorf("the page does not have %q", written)
		}
	}
	if strings.Count(page, "<details") != 2 || strings.Contains(page[own:], "<details open") || strings.Contains(page, "details open") {
		t.Errorf("the page has %d folded parts, want 2, both folded until asked for", strings.Count(page, "<details"))
	}
	bare := request(site, "/observabilidade")
	if bare.Code != http.StatusMovedPermanently || bare.Header().Get("Location") != "/observabilidade/" {
		t.Errorf("without the slash: status %d, to %q", bare.Code, bare.Header().Get("Location"))
	}
	answer := request(site, "/observabilidade/")
	if answer.Header().Get("Content-Type") != "text/html; charset=utf-8" || answer.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("headers: %v", answer.Header())
	}
	for _, address := range []string{"/observabilidade/x", "/observabilidade/index.html", "/observability.html", "/observability/", "/painel/observabilidade/", "/metrics"} {
		if status, _ := get(t, site, "GET", address); status != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", address, status)
		}
	}
	if status, _ := get(t, site, "POST", "/observabilidade/"); status != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", status)
	}

	// The home page leads to it, and the panel does not know of it.
	_, home := get(t, site, "GET", "/")
	_, panel := get(t, site, "GET", "/painel/")
	if !strings.Contains(home, `<a class="title" href="/observabilidade/">O servidor ao vivo</a>`) || strings.Contains(panel, "observabilidade") || strings.Contains(panel, "/v1/metrics") {
		t.Error("the home page should link to it, and the panel should not mention it")
	}
}

// The list of demonstrations of the home page: the page of what was
// answered comes first, and the last two are not ready and say so. The
// driving game, which is being made, has a page to try; the last one has no
// page to link to.
func TestDemonstrationsOfTheHomePage(t *testing.T) {
	_, home := get(t, site(t), "GET", "/")
	// Two lists, one for each area: the maps and the observability.
	var lists [][]string
	all := ""
	for _, rest := range strings.Split(home, `<ul class="demos">`)[1:] {
		list := rest[:strings.Index(rest, "</ul>")]
		lists = append(lists, strings.Split(list, "<li>")[1:])
		all += list
	}
	if len(lists) != 2 || len(lists[0]) != 8 || len(lists[1]) != 1 {
		t.Fatalf("%d lists of demonstrations: %v", len(lists), lists)
	}
	if strings.Count(all, `<span class="state ready">Pronta</span>`) != 8 || strings.Count(all, `<a class="title" href="/`) != 9 {
		t.Fatalf("%d demonstrations ready, %d with a page", strings.Count(all, `<span class="state ready">Pronta</span>`), strings.Count(all, `<a class="title" href="/`))
	}
	maps := lists[0]
	if !strings.Contains(maps[0], `href="/painel/pontos-de-interesse/"`) || !strings.Contains(maps[1], `href="/painel/rota/"`) {
		t.Errorf("the first two of the maps: %s", maps[0]+maps[1])
	}
	// The game is the last of the maps, as something that is being made, and
	// the buildings are the last of those that are ready, right above it.
	game := maps[len(maps)-1]
	if !strings.Contains(game, `<a class="title" href="/jogo/">Dirigir pelo mapa</a>`) || !strings.Contains(game, `<span class="state">Em desenvolvimento</span>`) || strings.Contains(game, "Pronta") {
		t.Errorf("the last of the maps: %s", game)
	}
	buildings := maps[len(maps)-2]
	if !strings.Contains(buildings, `<a class="title" href="/painel/construcoes/">Construções</a>`) || !strings.Contains(buildings, `<span class="state ready">Pronta</span>`) ||
		!strings.Contains(buildings, "As casas, os prédios e os galpões em volta de um ponto do mapa") || !strings.Contains(buildings, "A página mostra o pedido que foi feito, o retorno json e o tempo que o servidor levou.") {
		t.Errorf("the one above the game: %s", buildings)
	}
	live := lists[1][0]
	if !strings.Contains(live, `<a class="title" href="/observabilidade/">O servidor ao vivo</a>`) || !strings.Contains(live, `<span class="state ready">Pronta</span>`) ||
		!strings.Contains(live, "O que este servidor respondeu desde que subiu") {
		t.Errorf("the one of the observability: %s", live)
	}
	// Every demonstration that is listed has a page to go to.
	if strings.Count(all, "<li>") != 9 || strings.Count(all, `<a class="title" href="/`) != strings.Count(all, "<li>") {
		t.Errorf("%d demonstrations listed, %d with a page", strings.Count(all, "<li>"), strings.Count(all, `<a class="title" href="/`))
	}
}

// request sends a GET with optional headers and returns the answer.
func request(site http.Handler, address string, headers ...string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	sent := httptest.NewRequest("GET", address, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		sent.Header.Set(headers[i], headers[i+1])
	}
	site.ServeHTTP(recorder, sent)
	return recorder
}

func TestBundledFiles(t *testing.T) {
	site := site(t)
	library := request(site, "/assets/maplibre-gl.js")
	if library.Code != http.StatusOK || library.Body.Len() < 500_000 || !strings.Contains(library.Header().Get("Content-Type"), "javascript") {
		t.Errorf("map library: status %d, %d bytes, %q", library.Code, library.Body.Len(), library.Header().Get("Content-Type"))
	}
	for address, kind := range map[string]string{
		"/assets/maplibre-gl.css":                       "text/css",
		"/assets/pmtiles.js":                            "javascript",
		"/assets/sprites/light.json":                    "json",
		"/assets/sprites/light@2x.png":                  "image/png",
		"/assets/fonts/Noto%20Sans%20Regular/0-255.pbf": "protobuf",
		"/assets/fonts/Noto%20Sans%20Medium/0-255.pbf":  "protobuf",
		"/assets/fonts/Noto%20Sans%20Italic/0-255.pbf":  "protobuf",
		"/assets/site.css":                              "text/css",
		"/assets/site-fonts/Archivo.woff2":              "woff2",
		"/assets/favicon.svg":                           "svg",
	} {
		got := request(site, address)
		if got.Code != http.StatusOK || got.Body.Len() == 0 || !strings.Contains(got.Header().Get("Content-Type"), kind) {
			t.Errorf("%s: status %d, %d bytes, %q", address, got.Code, got.Body.Len(), got.Header().Get("Content-Type"))
		}
		// A browser keeps the file and asks each time whether it is still
		// the one: the answer to that is short, and a new version of the
		// program is never hidden behind an old copy.
		tag := got.Header().Get("ETag")
		if len(tag) < 10 || got.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: ETag %q, Cache-Control %q", address, tag, got.Header().Get("Cache-Control"))
		}
		if again := request(site, address, "If-None-Match", tag); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
			t.Errorf("%s, asked again with its tag: status %d, %d bytes", address, again.Code, again.Body.Len())
		}
		if other := request(site, address, "If-None-Match", `"another"`); other.Code != http.StatusOK || other.Body.Len() == 0 {
			t.Errorf("%s, asked with the tag of another version: status %d", address, other.Code)
		}
	}
	// Two files do not share a tag.
	if css, font := request(site, "/assets/site.css"), request(site, "/assets/maplibre-gl.css"); css.Header().Get("ETag") == font.Header().Get("ETag") {
		t.Error("two different files have the same tag")
	}
	// A range of letters that is not bundled is answered with nothing, not
	// with an error; anything else that does not exist is not found.
	if missing := request(site, "/assets/fonts/Noto%20Sans%20Regular/19968-20223.pbf"); missing.Code != http.StatusOK || missing.Body.Len() != 0 {
		t.Errorf("a range of letters that is not bundled: status %d, %d bytes", missing.Code, missing.Body.Len())
	}
	for _, address := range []string{"/assets/", "/assets/fonts/", "/assets/nothing.js", "/assets/fonts/x.txt", "/assets/../main.go", "/assets/%2e%2e/main.go"} {
		got := request(site, address)
		for hops := 0; got.Code >= 300 && got.Code < 400 && hops < 3; hops++ {
			got = request(site, got.Header().Get("Location"))
		}
		if got.Code != http.StatusNotFound {
			t.Errorf("%s: ends with status %d, want 404", address, got.Code)
		}
	}
}

func TestMapSource(t *testing.T) {
	// Without a file of tiles the style is the public one, and there are no tiles to give.
	online := site(t)
	if style := request(online, "/style.json"); style.Code != http.StatusNotFound {
		t.Errorf("style without tiles: status %d", style.Code)
	}
	for _, address := range []string{"/tiles/map.pmtiles", "/tiles/0-0/map.pmtiles"} {
		if got := request(online, address); got.Code != http.StatusNotFound {
			t.Errorf("%s without a file of tiles: status %d", address, got.Code)
		}
	}

	// With one, the style points at this server and nowhere else, and the
	// file is served a piece at a time.
	content := make([]byte, 100_000)
	for i := range content {
		content[i] = byte(i * 7)
	}
	path := filepath.Join(t.TempDir(), "map.pmtiles")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	mapTiles, err := openTiles(path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mapTiles.file.Close() })
	offline := siteWithTiles(t, mapTiles, "")

	// The page names the style of this server and no address of any other.
	if body := request(offline, "/painel/").Body.String(); !strings.Contains(body, "style: '/style.json'") || strings.Contains(body, "http") ||
		!strings.Contains(body, `const onlineTiles = "";`) || strings.Contains(body, onlineMark) {
		t.Error("the page with tiles should ask nothing of another machine")
	}
	// Unless the server is told where the tiles the file lacks can be had:
	// the page gets that address, as a text of its script, and no other.
	const elsewhere = "https://tiles.example/v4/{z}/{x}/{y}.mvt?key=a1&more=<b>"
	completed := request(siteWithTiles(t, mapTiles, elsewhere), "/painel/rota/").Body.String()
	if !strings.Contains(completed, `const onlineTiles = "https://tiles.example/v4/{z}/{x}/{y}.mvt?key=a1\u0026more=\u003cb\u003e";`) ||
		strings.Count(completed, "http") != 1 || !strings.Contains(completed, "style: '/style.json'") {
		t.Error("the page with tiles and an address for the ones that are missing should name that address, once")
	}

	style := request(offline, "/style.json")
	var decoded struct {
		Glyphs, Sprite string
		Sources        map[string]struct{ Type, URL string }
		Layers         []map[string]any
	}
	if err := json.Unmarshal(style.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	// The tiles are at an address of this server that names this file.
	tilesAt := mapTiles.address()
	if !strings.HasPrefix(tilesAt, "/tiles/") || !strings.HasSuffix(tilesAt, "/map.pmtiles") || len(tilesAt) < len("/tiles/x-x/map.pmtiles") {
		t.Fatalf("address of the tiles: %q", tilesAt)
	}
	if decoded.Glyphs != "http://example.com/assets/fonts/{fontstack}/{range}.pbf" || decoded.Sprite != "http://example.com/assets/sprites/light" ||
		decoded.Sources["protomaps"].URL != "pmtiles://http://example.com"+tilesAt || decoded.Sources["protomaps"].Type != "vector" || len(decoded.Layers) < 50 {
		t.Errorf("style: glyphs %q, sprite %q, source %+v, %d layers", decoded.Glyphs, decoded.Sprite, decoded.Sources["protomaps"], len(decoded.Layers))
	}
	if strings.Count(style.Body.String(), "http") != strings.Count(style.Body.String(), "http://example.com")+2 { // the two links of the credits
		t.Error("the style refers to another machine")
	}
	// Behind a proxy that speaks https, the addresses are https too.
	if secure := request(offline, "/style.json", "X-Forwarded-Proto", "https"); !strings.Contains(secure.Body.String(), `"https://example.com/assets/sprites/light"`) {
		t.Error("the style ignores X-Forwarded-Proto")
	}

	piece := request(offline, tilesAt, "Range", "bytes=1000-1999")
	if piece.Code != http.StatusPartialContent || !bytes.Equal(piece.Body.Bytes(), content[1000:2000]) || piece.Header().Get("Content-Range") != "bytes 1000-1999/100000" {
		t.Errorf("a piece of the tiles: status %d, %d bytes, %q", piece.Code, piece.Body.Len(), piece.Header().Get("Content-Range"))
	}
	if whole := request(offline, tilesAt); whole.Code != http.StatusOK || !bytes.Equal(whole.Body.Bytes(), content) {
		t.Errorf("the whole file: status %d, %d bytes", whole.Code, whole.Body.Len())
	}
	// A browser keeps the pieces it got and, asking for more, says which
	// file its pieces are of. The answer must then be the piece, not the
	// whole file: the map library takes the whole file for an error.
	tag := piece.Header().Get("ETag")
	if len(tag) < 5 || tag[0] != '"' || !strings.Contains(piece.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("a piece of the tiles: ETag %q, Cache-Control %q", tag, piece.Header().Get("Cache-Control"))
	}
	for _, condition := range []string{tag, piece.Header().Get("Last-Modified")} {
		more := request(offline, tilesAt, "Range", "bytes=2000-2999", "If-Range", condition)
		if more.Code != http.StatusPartialContent || !bytes.Equal(more.Body.Bytes(), content[2000:3000]) {
			t.Errorf("another piece, If-Range %s: status %d, %d bytes", condition, more.Code, more.Body.Len())
		}
	}

	// A new map under the same name, and the server started again, as after
	// geotiles: the new map has another address, the old address is gone,
	// and so nothing a browser kept of the old map is asked about again.
	// (With one address for both, the browser asked for a piece "if the
	// file is still the one of this date", and got the whole new file.)
	newer := append([]byte("another map"), content...)
	if err := os.WriteFile(path+".part", newer, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".part", path); err != nil {
		t.Fatal(err)
	}
	replaced, err := openTiles(path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { replaced.file.Close() })
	if replaced.address() == tilesAt {
		t.Fatalf("the new map has the address of the old one: %s", tilesAt)
	}
	restarted := siteWithTiles(t, replaced, "")
	if !strings.Contains(request(restarted, "/style.json").Body.String(), `"pmtiles://http://example.com`+replaced.address()+`"`) {
		t.Error("the style does not name the new map")
	}
	if old := request(restarted, tilesAt, "Range", "bytes=0-16383", "If-Range", piece.Header().Get("Last-Modified")); old.Code != http.StatusNotFound {
		t.Errorf("the address of the old map after it was replaced: status %d, %d bytes", old.Code, old.Body.Len())
	}
	if head := request(restarted, replaced.address(), "Range", "bytes=0-10"); head.Code != http.StatusPartialContent || head.Body.String() != "another map" {
		t.Errorf("the head of the new map: status %d, %q", head.Code, head.Body.String())
	}
	// The old server, still running, keeps serving the map it opened.
	if still := request(offline, tilesAt, "Range", "bytes=1000-1999"); still.Code != http.StatusPartialContent || !bytes.Equal(still.Body.Bytes(), content[1000:2000]) {
		t.Errorf("the old map from the server that opened it: status %d", still.Code)
	}
	// An address that names no file at all.
	for _, address := range []string{"/tiles/map.pmtiles", "/tiles/0-0/map.pmtiles", "/tiles/" + replaced.version + "/other.pmtiles"} {
		if got := request(restarted, address); got.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", address, got.Code)
		}
	}

	// openTiles: a file named on purpose must exist; the default one may not.
	if _, err := openTiles(filepath.Join(t.TempDir(), "nothing.pmtiles"), ""); err == nil {
		t.Error("a file of tiles that does not exist was accepted")
	}
	if found, err := openTiles("", t.TempDir()); found != nil || err != nil {
		t.Errorf("a data folder without map.pmtiles: %v, %v", found, err)
	}
	if found, err := openTiles("", filepath.Dir(path)); err != nil || found == nil || found.size != int64(len(newer)) || found.version != replaced.version {
		t.Errorf("a data folder with map.pmtiles: %+v, %v", found, err)
	} else {
		found.file.Close()
	}
}

func TestOnlineTiles(t *testing.T) {
	for _, good := range []string{
		"",
		"https://api.protomaps.com/tiles/v4/{z}/{x}/{y}.mvt?key=abc",
		"http://localhost:9000/{z}/{x}/{y}.pbf",
		"https://tiles.example/{y}/{x}/{z}",
	} {
		if got, err := onlineTiles(good); err != nil || got != good {
			t.Errorf("%q: %q, %v", good, got, err)
		}
	}
	for _, bad := range []string{
		"api.protomaps.com/tiles/v4/{z}/{x}/{y}.mvt",
		"ftp://tiles.example/{z}/{x}/{y}.mvt",
		"https:///{z}/{x}/{y}.mvt",
		"https://tiles.example/v4/tiles.json",
		"https://tiles.example/{z}/{x}.mvt",
		"https://tiles.example/{z}/{x}/{y}/{y}.mvt",
		"https://tiles.example/{Z}/{X}/{Y}.mvt",
		"minha-chave",
	} {
		if got, err := onlineTiles(bad); err == nil || got != "" {
			t.Errorf("%q should be refused: %q", bad, got)
		}
	}
}
