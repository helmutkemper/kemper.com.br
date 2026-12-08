#!/usr/bin/env bash
#
# One screen for the site on AWS: what is up there, what is being paid for,
# and the things to do about it, chosen by number. It does nothing to AWS
# that the scripts beside it do not do: it asks, calls them and shows
# what they say. Its fifth choice removes from AWS all that the site has
# there, the fixed address included, and then looks for anything that is
# left and could cost: the one to use when the site is not needed any more.
#
#   bash deploy/aws/menu.sh
#
# What it says is in Portuguese, the language of who it was made for; what
# the scripts it calls say is in English, as everywhere in this repository.
#
# Its second choice, finding the site up as the choices ask, offers to
# publish what the branch has now: a machine builds the code once, as it
# starts, so to publish is to take it down and bring up another. It does the
# two in one go, asked, and says first which commit is up and which is new.
#
# Its thirteenth choice looks over the whole account, in every region, with
# account.sh, and tells what is the site's from what is not: the one to use
# when the bill, or a message from AWS, speaks of something the site does
# not use. It only reads.
#
# Its fourteenth asks AWS, with bill.sh, what the account spent this month,
# service by service. That question costs US$ 0.01 on the bill of the
# account, so the menu says so and asks before it puts it.
#
# The choices made here (the name of the site, the machine, the hours) are
# kept from one time to the next in ~/.portfolio-geo-aws, a file of
# NAME=value lines that can be removed at any time. Nothing secret goes in it.
#
# The keys have a file of their own beside that one, ~/.portfolio-geo-keys,
# which only its owner can read: the key the visits to the pages are told
# to, the address of tiles on the internet for the rest of the map, which
# may carry a key, and the e-mail address the weekly reminder that the site
# is up is sent to. Both files are in the home folder, outside the
# project: nothing of them can be committed by mistake, and an update of
# the project leaves them alone. The scripts read the keys from that file;
# the menu never passes them on a command line, nor shows them whole.
#
# Environment:
#   AWS_REGION   where the site is          (default: sa-east-1)
#   STACK        name of the stack          (default: portfolio-geo)
#   PORTFOLIO_GEO_SETTINGS   another file for the choices (default: ~/.portfolio-geo-aws)
#   PORTFOLIO_GEO_KEYS       another file for the keys    (default: ~/.portfolio-geo-keys)
#
# It runs with the bash of macOS, which is an old one: nothing here needs a
# newer one.

set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"
settings_file="${PORTFOLIO_GEO_SETTINGS:-$HOME/.portfolio-geo-aws}"
keys_file="${PORTFOLIO_GEO_KEYS:-$HOME/.portfolio-geo-keys}"

# The choices, as they are before any is made. The machine is the smallest
# one the site was brought up on. The hours are those after which the
# machine ends itself; with 0 it does not, and stays until it is taken down.
domain=""
machine="t4g.small"
hours="6"
test_certificate="0"
# The keys, none before any is given, and the address of the reminder,
# which is kept with them.
visits_key=""
tiles_online=""
reminder_email=""

# --- small things ---------------------------------------------------------------------

rule() { echo "------------------------------------------------------------------------"; }
tab="$(printf '\t')"

# answer asks one line of whoever is at the keyboard and leaves it in $answer.
# With nobody there to answer (the input ended), the menu ends.
answer=""
ask() {
	printf '%s' "$1"
	if ! IFS= read -r answer; then
		echo
		exit 0
	fi
}

# confirmed asks for a yes: only "s" or "sim" is one.
confirmed() {
	ask "$1 [s/N] "
	case "$answer" in
	s | S | sim | Sim | SIM) return 0 ;;
	*) return 1 ;;
	esac
}

pause() { ask "
Enter para voltar ao menu. "; }

# A step that was interrupted with Ctrl+C leaves the menu standing; at the
# menu itself, Ctrl+C leaves.
busy=0
trap 'if [ "$busy" = 1 ]; then echo; echo "(interrompido)"; else echo; exit 130; fi' INT

# --- the choices, kept in a file ---------------------------------------------------------

load_settings() {
	[ -f "$settings_file" ] || return 0
	local name value
	while IFS='=' read -r name value; do
		case "$name" in
		DOMAIN) domain="$(printf '%s' "$value" | tr '[:upper:]' '[:lower:]')" ;;
		MACHINE) machine="$value" ;;
		HOURS) hours="$value" ;;
		TEST_CERTIFICATE) test_certificate="$value" ;;
		esac
	done <"$settings_file"
	# A file written by hand may hold anything: what is not understood is not kept.
	case "$hours" in
	'' | *[!0-9]* | ????*) hours="6" ;;
	esac
	hours=$((10#$hours))
	[ "$hours" -le 72 ] || hours="6"
	case "$test_certificate" in
	0 | 1) ;;
	*) test_certificate="0" ;;
	esac
	[ -n "$machine" ] || machine="t4g.small"
}

save_settings() {
	{
		echo "DOMAIN=$domain"
		echo "MACHINE=$machine"
		echo "HOURS=$hours"
		echo "TEST_CERTIFICATE=$test_certificate"
	} >"$settings_file" 2>/dev/null || echo "aviso: as opções não puderam ser guardadas em $settings_file"
}

# --- the keys, kept in a file of their own ---------------------------------------------------

# good_visits_key and good_tiles say whether a key is one the scripts take:
# the same that up.sh and the template hold them to.
good_visits_key() {
	printf '%s' "$1" | LC_ALL=C grep -Eq '^[A-Za-z0-9._~-]+$' || return 1
	[ "${#1}" -ge 16 ] && [ "${#1}" -le 200 ]
}
good_tiles() {
	printf '%s' "$1" | LC_ALL=C grep -Eq '^https://[A-Za-z0-9._~:/?&=%{}+,@-]+$' || return 1
	[ "${#1}" -le 508 ] || return 1
	local part without
	for part in z x y; do
		without="${1//\{$part\}/}"
		[ $((${#1} - ${#without})) -eq 3 ] || return 1
	done
}

# The file is read as the scripts read it: what follows the name and its
# sign, whole, and the last line when a name is there twice.
# good_email says whether an address is one reminder-on.sh takes.
good_email() {
	case "$1" in
	*"
"*) return 1 ;;
	esac
	printf '%s' "$1" | LC_ALL=C grep -Eq '^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,24}$' || return 1
	[ "${#1}" -le 250 ]
}

# shown_email says an address by its first letter and its domain: what the
# menu writes may be copied to other places.
shown_email() {
	echo "${1:0:1}...@${1#*@}"
}

load_keys() {
	visits_key="" tiles_online="" reminder_email=""
	[ -f "$keys_file" ] || return 0
	visits_key="$(sed -n 's/^VISITS_KEY=//p' "$keys_file" | tail -n 1)"
	tiles_online="$(sed -n 's/^TILES_ONLINE=//p' "$keys_file" | tail -n 1)"
	reminder_email="$(sed -n 's/^REMINDER_EMAIL=//p' "$keys_file" | tail -n 1)"
	if [ -n "$reminder_email" ] && ! good_email "$reminder_email"; then
		echo "aviso: o e-mail do lembrete em $keys_file não é um endereço de e-mail e foi deixado de lado"
		reminder_email=""
	fi
	# A file written by hand may hold anything: a key the scripts would
	# refuse is said, and is not one.
	if [ -n "$visits_key" ] && ! good_visits_key "$visits_key"; then
		echo "aviso: a chave das visitas em $keys_file não serve (de 16 a 200 letras, dígitos, . - _ ~) e foi deixada de lado"
		visits_key=""
	fi
	if [ -n "$tiles_online" ] && ! good_tiles "$tiles_online"; then
		echo "aviso: o endereço dos tiles em $keys_file não serve (https, com {z}, {x} e {y}, sem espaço nem aspas) e foi deixado de lado"
		tiles_online=""
	fi
}

# save_keys writes the file for its owner alone, whole, and removes it when
# there is no key left to keep.
save_keys() {
	if [ -z "$visits_key$tiles_online$reminder_email" ]; then
		rm -f "$keys_file"
		return
	fi
	(
		umask 077
		{
			echo "VISITS_KEY=$visits_key"
			echo "TILES_ONLINE=$tiles_online"
			[ -z "$reminder_email" ] || echo "REMINDER_EMAIL=$reminder_email"
		} >"$keys_file"
	) 2>/dev/null || echo "aviso: as chaves não puderam ser guardadas em $keys_file"
	chmod 600 "$keys_file" 2>/dev/null || true
}

# mark_of_keys is the mark up.sh gives the stack for these keys: which there
# are, and a number that changes when either does. Nothing for no keys.
mark_of_keys() {
	[ -n "$visits_key$tiles_online" ] || return 0
	local which=""
	[ -z "$visits_key" ] || which="v"
	[ -z "$tiles_online" ] || which="${which}t"
	echo "$which-$(printf '%s\n%s\n' "$visits_key" "$tiles_online" | cksum | cut -d ' ' -f 1)"
}

# keys_in_words says a mark as which keys it stands for.
keys_in_words() {
	case "$1" in
	vt-*) echo "com a chave das visitas e os tiles on-line" ;;
	v-*) echo "com a chave das visitas" ;;
	t-*) echo "com os tiles on-line" ;;
	*) echo "sem chaves" ;;
	esac
}

# where_tiles_are says the address of the tiles by its host alone: the rest
# may be a key.
where_tiles_are() {
	local host="${tiles_online#https://}"
	host="${host%%[/?]*}"
	echo "${host##*@}"
}

describe_keys() {
	if [ -n "$visits_key" ]; then
		echo "  chave das visitas:  definida (termina em ${visits_key:$((${#visits_key} - 4))})"
	else
		echo "  chave das visitas:  nenhuma (as visitas são contadas, mas não há como ler)"
	fi
	if [ -n "$tiles_online" ]; then
		echo "  tiles on-line:      de $(where_tiles_are)"
	else
		echo "  tiles on-line:      nenhum (o mapa termina onde termina o recorte)"
	fi
}

change_keys() {
	echo
	echo "As chaves ficam em $keys_file, só neste computador e fora do repositório."
	echo "A máquina recebe as chaves quando sobe: mudar uma pede subir o site de novo."
	echo
	describe_keys
	echo
	echo "Chave das visitas: quem a tem lê as visitas contadas (opção 10)."
	ask "  g = gerar uma nova   - = tirar   Enter = manter   ou cole uma: "
	case "$answer" in
	'') ;;
	-) visits_key="" ;;
	g | G)
		# Sixteen bytes of the system, written as 32 letters and digits.
		local drawn
		drawn="$(od -An -N16 -tx1 /dev/urandom 2>/dev/null | tr -d ' \n')"
		if good_visits_key "$drawn"; then
			visits_key="$drawn"
			echo "  gerada."
		else
			echo "  não foi possível gerar uma chave neste computador: fica como estava"
		fi
		;;
	*)
		if good_visits_key "$answer"; then
			visits_key="$answer"
		else
			echo "  não serve: de 16 a 200 letras, dígitos, ponto, hífen, sublinhado ou til. Fica como estava."
		fi
		;;
	esac
	echo "Tiles on-line: desenham o mapa fora do recorte. Se o endereço tem chave, ela fica à vista de"
	echo "quem abre o site, porque é o navegador que busca esses tiles."
	ask "  - = tirar   Enter = manter   ou cole o endereço, com https, {z}, {x} e {y}: "
	case "$answer" in
	'') ;;
	-) tiles_online="" ;;
	*)
		if good_tiles "$answer"; then
			tiles_online="$answer"
		else
			echo "  não serve: começa com https://, tem {z}, {x} e {y} uma vez cada, sem espaço nem aspas. Fica como estava."
		fi
		;;
	esac
	save_keys
	echo
	echo "Ficou assim:"
	describe_keys
	if [ -n "$machine_state" ] && [ "$site_keys" != "$(mark_of_keys)" ]; then
		echo
		echo "A máquina no ar está $(keys_in_words "$site_keys"), ou com outras: a opção 2 troca a máquina."
	fi
}

fetch_visits() {
	needs_aws || return
	echo
	run_script visits
}

# reminder_choice turns the weekly reminder on or off, and keeps the address
# it is sent to. The reminder goes with the site: bringing the site up turns
# it on when there is an address, and taking the site down turns it off.
reminder_choice() {
	needs_aws || return
	echo
	echo "Lembrete semanal por e-mail: toda segunda-feira às 9h, pelo horário do Recife, a AWS escreve"
	echo "dizendo que o site continua no ar e sendo cobrado, e como desligar. Ele acompanha o site: liga"
	echo "quando o site sobe e desliga quando o site é derrubado. Não custa nada que se possa medir."
	echo
	if [ -n "$reminder_email" ]; then
		echo "  e-mail:  $(shown_email "$reminder_email")"
	else
		echo "  e-mail:  nenhum"
	fi
	case "$reminder_state" in
	on) echo "  estado:  ligado" ;;
	broken) echo "  estado:  ficou pela metade numa tentativa anterior" ;;
	*) echo "  estado:  desligado" ;;
	esac
	echo
	if [ -n "$reminder_state" ]; then
		ask "d = desligar   e = trocar o e-mail   Enter = voltar: "
		case "$answer" in
		d | D)
			echo
			run_script reminder-off
			return
			;;
		e | E) ;;
		*) return ;;
		esac
	fi
	if [ -n "$reminder_email" ]; then
		ask "E-mail do lembrete (Enter = manter $(shown_email "$reminder_email"); - = tirar): "
	else
		ask "E-mail do lembrete (Enter = voltar): "
	fi
	case "$answer" in
	'') [ -n "$reminder_email" ] || return ;;
	-)
		reminder_email=""
		save_keys
		echo "  o e-mail foi tirado."
		if [ -n "$reminder_state" ]; then
			echo
			run_script reminder-off
		fi
		return
		;;
	*)
		if good_email "$answer"; then
			reminder_email="$answer"
			save_keys
		else
			echo "  \"$answer\" não é um endereço de e-mail: nada mudou."
			return
		fi
		;;
	esac
	echo
	if [ -z "$machine_state" ]; then
		echo "O e-mail ficou guardado. O site não está no ar: o lembrete é ligado junto quando ele subir (opção 2)."
		return
	fi
	if run_script reminder-on; then
		echo
		echo "A AWS só envia o lembrete depois que você abrir o link do e-mail de confirmação dela."
	fi
}

# keep_visits fetches what the machine that is up has counted, before the
# machine goes and its disk with it: when it was given the key of the
# visits and this computer has one. It says whether to go on: yes when
# there was nothing to fetch, or it was fetched, or whoever is at the
# keyboard says to go on without.
keep_visits() {
	case "$site_keys" in
	v*) ;;
	*) return 0 ;;
	esac
	[ -n "$machine_state" ] && [ -n "$site_name" ] && [ -n "$visits_key" ] || return 0
	echo "Antes, as visitas que esta máquina contou são guardadas: elas somem com o disco dela."
	if run_script visits; then
		echo
		return 0
	fi
	echo
	confirmed "As visitas não puderam ser guardadas. Seguir assim mesmo?"
}

# --- the site on this computer -----------------------------------------------------------------

# view_here runs the site on this computer, from the code as it is in the
# folder of the project, for a change to be seen before a machine is given
# it. Nothing of AWS is touched, and no visit is counted. The server stays
# in front, writing what it does, until Ctrl+C; the browser is opened at
# it as soon as it answers, where the system has a way to open one.
view_here() {
	local project data local_address="localhost:8080"
	project="$(cd "$here/../.." && pwd)"
	data="${PORTFOLIO_GEO_DATA:-$project/data/geo}"
	echo
	if ! command -v go >/dev/null 2>&1; then
		echo "Falta o Go neste computador: o site é compilado na hora, a partir do código da pasta do projeto."
		return
	fi
	echo "O site vai rodar neste computador, com o código como está em $project,"
	echo "para ver uma mudança antes de subir. Nada na AWS é tocado, e nenhuma visita é contada."
	echo "  endereço:      http://$local_address/"
	echo "  dados do mapa: $data"
	echo "  para parar e voltar ao menu: Ctrl+C"
	if [ ! -d "$data" ]; then
		echo "Essa pasta de dados não existe: o servidor baixa o mapa e monta tudo antes (uns 430 MB, alguns"
		echo "minutos), e a página mostra os passos."
	fi
	confirmed "Rodar agora?" || return
	echo
	echo "Compilando e subindo (a primeira vez leva um pouco mais)..."
	busy=1
	# The browser is opened once the server answers, by a watcher that ends
	# with it.
	local opener=""
	if command -v open >/dev/null 2>&1; then
		opener="open"
	elif command -v xdg-open >/dev/null 2>&1; then
		opener="xdg-open"
	fi
	local watcher=""
	if [ -n "$opener" ] && command -v curl >/dev/null 2>&1; then
		(
			tries=0
			while [ "$tries" -lt 90 ]; do
				if curl --silent --output /dev/null --max-time 2 "http://$local_address/"; then
					"$opener" "http://$local_address/" >/dev/null 2>&1 || true
					break
				fi
				sleep 1
				tries=$((tries + 1))
			done
		) &
		watcher=$!
	fi
	if [ -n "$tiles_online" ]; then
		(cd "$project" && go run ./cmd/geoserver -data "$data" -addr "$local_address" -no-visits -tiles-online "$tiles_online")
	else
		(cd "$project" && go run ./cmd/geoserver -data "$data" -addr "$local_address" -no-visits)
	fi
	[ -z "$watcher" ] || kill "$watcher" 2>/dev/null || true
	busy=0
	echo
	echo "O site local parou."
}

# --- what AWS says ----------------------------------------------------------------------

have_aws() { command -v aws >/dev/null 2>&1; }

# signed_in leaves the number of the account in $account, or nothing.
account=""
signed_in() {
	account=""
	have_aws || return 1
	account="$(aws sts get-caller-identity --query Account --output text 2>/dev/null || true)"
	case "$account" in
	'' | None) account="" && return 1 ;;
	esac
	return 0
}

# needs_aws says what is missing for a step that talks to AWS, and fails.
needs_aws() {
	if ! have_aws; then
		echo "O AWS CLI não está instalado neste computador: a opção 7 instala."
		return 1
	fi
	if ! signed_in; then
		echo "O AWS CLI não está ligado a nenhuma conta agora: a opção 6 faz o login."
		return 1
	fi
	return 0
}

# look_up reads from AWS what the head of the menu shows: the stack, the
# machine and the fixed address. The name the site is up with is taken from
# its address: https://name/ is a site with a name, and anything else is the
# address of the machine itself, of a site without one.
stack_status=""
machine_state=""
machine_type=""
site_url=""
site_name=""
site_hours=""
site_keys=""
reminder_state=""
fixed_address=""
fixed_allocation=""
look_up() {
	stack_status="" machine_state="" machine_type="" site_url="" site_name="" site_hours="" site_keys="" reminder_state="" fixed_address="" fixed_allocation=""
	# The weekly reminder is a stack of its own: on, or left half made.
	case "$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack-reminder" \
		--query 'Stacks[0].StackStatus' --output text 2>/dev/null || true)" in
	'') ;;
	CREATE_COMPLETE | UPDATE_COMPLETE) reminder_state="on" ;;
	*) reminder_state="broken" ;;
	esac
	stack_status="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
		--query 'Stacks[0].StackStatus' --output text 2>/dev/null || true)"
	[ "$stack_status" != "None" ] || stack_status=""
	if [ -n "$stack_status" ]; then
		local instance
		instance="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
			--query "Stacks[0].Outputs[?OutputKey=='InstanceId'].OutputValue" --output text 2>/dev/null || true)"
		site_url="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
			--query "Stacks[0].Outputs[?OutputKey=='Url'].OutputValue" --output text 2>/dev/null || true)"
		case "$instance" in
		i-*)
			read -r machine_state machine_type <<<"$(aws --region "$region" ec2 describe-instances --instance-ids "$instance" \
				--query 'Reservations[0].Instances[0].[State.Name, InstanceType]' --output text 2>/dev/null || true)"
			;;
		esac
		case "$machine_state" in
		pending | running | stopping | stopped) ;;
		*) machine_state="" ;;
		esac
		case "$site_url" in
		https://*)
			site_name="${site_url#https://}"
			site_name="${site_name%%/*}"
			;;
		esac
		# The hours the machine was started with: what is not a number is not known.
		if [ -n "$machine_state" ]; then
			site_hours="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
				--query "Stacks[0].Parameters[?ParameterKey=='HoursToLive'].ParameterValue" --output text 2>/dev/null || true)"
			case "$site_hours" in
			'' | *[!0-9]*) site_hours="" ;;
			esac
			# The keys it was given, by their mark; a stack of before the
			# keys has no such thing, and was given none.
			site_keys="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
				--query "Stacks[0].Parameters[?ParameterKey=='KeysMark'].ParameterValue" --output text 2>/dev/null || true)"
			case "$site_keys" in
			v-* | t-* | vt-*) ;;
			*) site_keys="" ;;
			esac
		fi
	fi
	read -r fixed_allocation fixed_address <<<"$(aws --region "$region" ec2 describe-addresses \
		--filters "Name=tag:Name,Values=$stack-address" \
		--query 'Addresses[0].[AllocationId, PublicIp]' --output text 2>/dev/null || true)"
	case "$fixed_allocation" in
	eipalloc-*) ;;
	*) fixed_allocation="" fixed_address="" ;;
	esac
}

# head_of_menu says, before the choices, what there is on AWS and what of it
# is being paid for at this moment.
head_of_menu() {
	rule
	echo " O site na AWS"
	rule
	if ! have_aws; then
		echo " AWS CLI:  não instalado (opção 7)"
		return
	fi
	if ! signed_in; then
		echo " Conta:    sem login (opção 6)"
		return
	fi
	look_up
	echo " Conta:    $account, região $region"
	local paying=""
	if [ -z "$stack_status" ]; then
		echo " Site:     fora do ar; não há máquina"
	elif [ -n "$machine_state" ]; then
		echo " Site:     máquina $machine_type ligada ($machine_state): $site_url"
		case "$site_hours" in
		'') ;;
		0) echo " Prazo:    nenhum: fica ligada, e custando, até ser derrubada" ;;
		*) echo " Prazo:    desliga-se sozinha $site_hours horas depois de ligada" ;;
		esac
		case "$site_keys" in
		v*) echo " Visitas:  contadas, e lidas com a chave (opção 10)" ;;
		*) echo " Visitas:  contadas, mas a máquina subiu sem a chave: não há como ler (opção 9, depois a 2)" ;;
		esac
		paying="a máquina"
	else
		echo " Site:     fora do ar; a máquina já se desligou e ficou só a pilha vazia, que não custa (a opção 3 limpa)"
	fi
	case "$reminder_state" in
	on)
		if [ -n "$machine_state" ]; then
			echo " Lembrete: por e-mail, toda segunda-feira às 9h (opção 11)"
		else
			echo " Lembrete: ligado, mas o site não está no ar: a opção 11 desliga"
		fi
		;;
	broken) echo " Lembrete: ficou pela metade numa tentativa anterior: a opção 11 limpa" ;;
	*) [ -z "$machine_state" ] || echo " Lembrete: desligado (opção 11)" ;;
	esac
	if [ -n "$fixed_address" ]; then
		echo " IP fixo:  $fixed_address, reservado: US\$ 0,005 por hora, uns US\$ 3,60 por mês, com ou sem máquina"
		if [ -n "$paying" ]; then paying="$paying e o IP fixo"; else paying="só o IP fixo"; fi
	else
		echo " IP fixo:  nenhum"
	fi
	# The names of a domain lead to the fixed address, and a machine that was
	# brought up without the name of the site is not at it.
	if [ -n "$machine_state" ] && [ -z "$site_name" ] && [ -n "$fixed_address" ]; then
		echo " Atenção:  a máquina está no ar sem o nome do site, fora do IP fixo: o domínio que aponta"
		echo "           para $fixed_address não responde. A opção 2 corrige."
	fi
	echo " Cobrando agora:  ${paying:-nada do site}"
}

# --- the steps ---------------------------------------------------------------------------

# run_script calls one of the scripts beside this one, with what it is
# given added to the environment. The stack and the region are in the
# environment already, or are the same ones the scripts take when not told.
run_script() {
	local script="$1"
	shift
	busy=1
	# The scripts take the keys from the file of keys, which they find as
	# this does, and not from what the environment of the menu may have.
	env -u VISITS_KEY -u TILES_ONLINE -u REMINDER_EMAIL "$@" bash "$here/$script.sh"
	local status=$?
	busy=0
	return $status
}

show_status() {
	needs_aws || return
	run_script status
}

# kind_in_words says in Portuguese a kind of thing, as account.sh names it.
kind_in_words() {
	case "$1" in
	machine) echo "máquina" ;;
	disk) echo "disco" ;;
	copy) echo "cópia de disco" ;;
	address) echo "IP reservado" ;;
	gateway) echo "NAT gateway" ;;
	balancer) echo "balanceador de carga" ;;
	database) echo "banco de dados (RDS)" ;;
	stack) echo "pilha do CloudFormation" ;;
	mail) echo "identidade de e-mail (SES)" ;;
	bucket) echo "bucket do S3" ;;
	zone) echo "zona de DNS (Route 53)" ;;
	*) echo "$1" ;;
	esac
}

# how_it_is_charged says, of a kind of thing, what AWS charges for. No
# prices: they change, and the bill has them.
how_it_is_charged() {
	case "$1" in
	machine) echo "cobra por hora enquanto ligada; parada, cobra só o disco dela" ;;
	disk) echo "cobra por GB guardado, por mês, em uso ou não" ;;
	copy) echo "cobra por GB guardado, por mês" ;;
	address) echo "cobra por hora, em uso ou não" ;;
	gateway) echo "cobra por hora, e pelo que passa por ele" ;;
	balancer) echo "cobra por hora, e pelo que passa por ele" ;;
	database) echo "cobra por hora enquanto ligado, e pelo disco mesmo parado" ;;
	stack) echo "não cobra; é só a lista do que foi criado junto, e o que custa é o que ela criou" ;;
	mail) echo "não cobra por existir; o SES cobra pelos e-mails enviados" ;;
	bucket) echo "cobra pelo que está guardado nele; vazio, não cobra" ;;
	zone) echo "cobra por mês, usada ou não" ;;
	*) echo "veja na fatura" ;;
	esac
}

# list_found writes, of the lines account.sh left in a file, those of one
# owner: where, the kind in words, the name, and what there is to say of it.
list_found() {
	local whose where what name detail
	while IFS="$tab" read -r whose where what name detail; do
		[ "$whose" = "$1" ] || continue
		[ "$where" != "global" ] || where="conta toda"
		case "$detail" in
		"in use") detail="em uso" ;;
		"not in use") detail="sem uso" ;;
		"since "*) detail="desde ${detail#since }" ;;
		*" records") detail="${detail% records} registros" ;;
		esac
		if [ "$name" = "-" ]; then
			echo "  $where  $(kind_in_words "$what"): $detail"
		else
			echo "  $where  $(kind_in_words "$what"): $name ($detail)"
		fi
	done <"$2"
}

# show_account looks over the whole account with account.sh and says what
# it found in the words of the menu: what is the site's, what is not, and
# what could not be looked at. Nothing on AWS is touched by it.
show_account() {
	needs_aws || return
	local found looked kinds what
	found="$(mktemp "${TMPDIR:-/tmp}/account-found.XXXXXX")" || {
		echo "Não foi possível criar um arquivo de trabalho."
		return
	}
	echo
	echo "Olhando a conta inteira, em todas as regiões. Só lê: não muda nada na AWS e não custa."
	echo "Leva até um minuto..."
	if ! run_script account >"$found"; then
		rm -f "$found"
		echo
		echo "A conta não pôde ser olhada: o motivo está dito acima."
		return
	fi
	looked="$(grep -c "^looked$tab" "$found" || true)"
	echo
	rule
	if [ "$looked" = 1 ]; then
		echo " A conta inteira: 1 região olhada"
	else
		echo " A conta inteira: $looked regiões olhadas"
	fi
	rule
	echo "Do site (pilha $stack, em $region):"
	if grep -q "^site$tab" "$found"; then
		list_found site "$found"
	else
		echo "  nada: nem máquina, nem IP reservado, nem lembrete"
	fi
	echo
	if grep -q "^other$tab" "$found"; then
		echo "ALÉM DO SITE:"
		list_found other "$found"
		echo
		echo "Como a AWS cobra por cada tipo:"
		kinds="$(grep "^other$tab" "$found" | cut -f 3 | LC_ALL=C sort -u)"
		for what in $kinds; do
			echo "  $(kind_in_words "$what"): $(how_it_is_charged "$what")"
		done
		echo
		echo "Nada disto foi criado pelos scripts deste projeto, e nada foi mexido. Confira no console da"
		echo "AWS, na região dita em cada linha, se é seu e se ainda é preciso."
	else
		echo "Além do site: nada, nos tipos de coisa olhados."
	fi
	if grep -q "^unseen$tab" "$found"; then
		echo
		echo "NÃO DEU PARA OLHAR (a AWS não respondeu, ou este login não tem permissão):"
		list_found unseen "$found"
		echo "Do que está nesta lista nada se sabe: pode haver ou não."
	fi
	echo
	echo "O que foi olhado, em cada região: máquinas, discos, cópias de disco, IPs reservados, NAT"
	echo "gateways, balanceadores de carga, bancos de dados RDS, pilhas do CloudFormation e identidades"
	echo "de e-mail do SES. E, na conta toda: buckets do S3 e zonas de DNS do Route 53."
	echo
	echo "O que isto não vê: os outros serviços da AWS. A fatura mostra tudo o que a conta gasta: no"
	echo "console da AWS, em Billing and Cost Management, na página Bills. A opção 14 pergunta o gasto"
	echo "do mês à AWS, por US\$ 0,01."
	rm -f "$found"
}

# show_bill asks AWS, with bill.sh, what the account spent this month, and
# says it in the words of the menu. The question costs a cent on the bill
# of the account: it is asked only after a yes, and once.
show_bill() {
	needs_aws || return
	local found errors from state
	echo
	echo "A AWS cobra US\$ 0,01 por esta consulta, na fatura da conta. Os mesmos valores estão, de graça,"
	echo "no console da AWS: Billing and Cost Management, página Bills."
	if ! confirmed "Fazer a consulta, por US\$ 0,01?"; then
		echo "Nada foi perguntado à AWS, e nada foi cobrado."
		return
	fi
	found="$(mktemp "${TMPDIR:-/tmp}/bill-found.XXXXXX")" || found=""
	errors="$(mktemp "${TMPDIR:-/tmp}/bill-errors.XXXXXX")" || errors=""
	if [ -z "$found" ] || [ -z "$errors" ]; then
		rm -f "$found" "$errors"
		echo "Não foi possível criar um arquivo de trabalho. Nada foi perguntado à AWS."
		return
	fi
	echo
	echo "Perguntando à AWS..."
	if ! run_script bill PAID=yes >"$found" 2>"$errors"; then
		cat "$errors"
		echo
		if grep -qi "not enabled for cost explorer" "$errors"; then
			echo "O Cost Explorer, que responde a esta consulta, não está ligado nesta conta. Liga-se uma vez,"
			echo "no console da AWS: Billing and Cost Management, Cost Explorer. Depois de ligado não se"
			echo "desliga, e os valores levam até um dia para aparecer."
		elif grep -q "not authorized to perform: ce:" "$errors"; then
			echo "Este login não tem permissão para ver os gastos da conta (ce:GetCostAndUsage)."
		elif grep -q "DataUnavailable" "$errors"; then
			echo "A AWS ainda não tem os valores. Se o Cost Explorer foi ligado há pouco, leva até um dia."
		fi
		echo "A consulta não deu certo: o motivo está dito acima."
		rm -f "$found" "$errors"
		return
	fi
	from="$(grep "^period$tab" "$found" | cut -f 2)"
	state="$(grep "^period$tab" "$found" | cut -f 4)"
	echo
	rule
	if [ "$state" = "final" ]; then
		echo " O que a conta gastou neste mês, desde ${from:8:2}/${from:5:2}"
	else
		echo " O que a conta gastou neste mês, desde ${from:8:2}/${from:5:2} (estimativa: o mês não fechou)"
	fi
	rule
	if grep -q "^cost$tab" "$found"; then
		# The amounts come with all their decimals: here they are money, with
		# the comma of Portuguese. What was used and cost nothing is named apart.
		awk -F "$tab" '
			function money(value,   text) { text = sprintf("%.2f", value); sub(/\./, ",", text); return text }
			function coin(unit) { return unit == "USD" ? "US$" : unit }
			$1 != "cost" { next }
			{ amount = $3 + 0; total += amount; unit = $4 }
			amount == 0 { free = free (free == "" ? "" : ", ") $2; next }
			amount > -0.005 && amount < 0.005 { printf "  menos de %s 0,01  %s\n", coin($4), $2; next }
			{ printf "  %s %8s  %s\n", coin($4), money(amount), $2 }
			END {
				printf "  %s %8s  total\n", coin(unit), money(total)
				if (free != "") printf "\nUsado sem custo: %s.\n", free
			}' "$found"
	else
		echo "  nada: a AWS não tem gasto nenhum a contar neste mês."
	fi
	if grep -q "^more$tab" "$found"; then
		echo
		echo "A AWS tem mais serviços a contar do que couberam em uma resposta, e o resto custaria outra"
		echo "consulta: o total acima não é o da conta inteira. A fatura, no console, mostra todos."
	fi
	echo
	echo "Os valores são os da AWS, pelos dias do relógio dela (UTC), e chegam com até um dia de atraso."
	echo "A consulta foi feita uma vez, e custou US\$ 0,01 à conta."
	rm -f "$found" "$errors"
}

describe_choices() {
	if [ -n "$domain" ]; then
		echo "  nome do site:   $domain  (https://$domain, com certificado do Let's Encrypt)"
	else
		echo "  nome do site:   nenhum  (o site fica no endereço da máquina, sem HTTPS)"
	fi
	echo "  máquina:        $machine"
	if [ "$hours" = "0" ]; then
		echo "  prazo:          nenhum: fica ligada, e custando, até ser derrubada"
	else
		echo "  desliga-se em:  $hours horas"
	fi
	if [ -n "$domain" ] && [ "$test_certificate" = "1" ]; then
		echo "  certificado:    de TESTE (os navegadores recusam)"
	fi
	local keys
	keys="$(keys_in_words "$(mark_of_keys)")"
	echo "  chaves:         ${keys#com } (opção 9)"
}

change_choices() {
	echo
	echo "Enter mantém o que está entre colchetes."
	ask "Nome do site, sem www; um traço (-) para nenhum [${domain:-nenhum}]: "
	case "$answer" in
	'') ;;
	-) domain="" ;;
	*) domain="$(printf '%s' "$answer" | tr '[:upper:]' '[:lower:]')" ;;
	esac
	echo "Máquina:  1) t4g.small, 2 GB   2) t4g.medium, 4 GB   3) t4g.large, 8 GB   ou o nome de outra"
	ask "Máquina [$machine]: "
	case "$answer" in
	'') ;;
	1) machine="t4g.small" ;;
	2) machine="t4g.medium" ;;
	3) machine="t4g.large" ;;
	*) machine="$answer" ;;
	esac
	echo "Prazo: horas até a máquina se desligar sozinha, de 1 a 72; ou 0, sem prazo: fica ligada"
	echo "até ser derrubada, para um site que tem de estar lá dia e noite."
	ask "Horas [$hours]: "
	case "$answer" in
	'') ;;
	*[!0-9]* | ????*) echo "  \"$answer\" não é um número de 0 a 72: ficam $hours" ;;
	*)
		if [ "$((10#$answer))" -le 72 ]; then
			hours="$((10#$answer))"
		else
			echo "  fora de 0 a 72: ficam $hours"
		fi
		;;
	esac
	if [ -n "$domain" ]; then
		local now="não"
		[ "$test_certificate" = "0" ] || now="sim"
		ask "Certificado de teste, que não gasta os 5 de verdade da semana (s/n) [$now]: "
		case "$answer" in
		s | S | sim) test_certificate="1" ;;
		n | N | nao | não) test_certificate="0" ;;
		esac
	fi
	save_settings
	echo
	echo "Ficou assim:"
	describe_choices
}

# in_short says a site in one line: its name, its machine, its end and its keys.
in_short() {
	local name="$1" end="sem prazo"
	[ -n "$name" ] || name="sem nome"
	case "$3" in
	0) ;;
	'') end="prazo não lido" ;;
	*) end="desliga-se em $3 horas" ;;
	esac
	echo "$name, $2, $end, $(keys_in_words "$4")"
}

# stack_parameter says one of the things the stack of the site was asked for
# with, as AWS keeps them.
stack_parameter() {
	aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
		--query "Stacks[0].Parameters[?ParameterKey=='$1'].ParameterValue" --output text 2>/dev/null || true
}

# code_of_the_site finds out which commit the machine that is up was made
# at, and which one its branch has now, and leaves them in $published and
# $latest: empty when not known. A stack made before the commit was kept
# has none, and without git or the internet the branch cannot be asked.
published=""
latest=""
code_of_the_site() {
	local from branch
	from="$(stack_parameter RepoUrl)"
	branch="$(stack_parameter RepoRef)"
	published="$(stack_parameter RepoCommit)"
	latest=""
	case "$published" in
	'' | *[!0-9a-f]*) published="" ;;
	esac
	case "$from" in
	https://*) ;;
	*) return 0 ;;
	esac
	command -v git >/dev/null 2>&1 || return 0
	latest="$(GIT_TERMINAL_PROMPT=0 git -c credential.helper= ls-remote "$from" "$branch" 2>/dev/null | head -n 1 | cut -f 1 || true)"
	case "$latest" in
	'' | *[!0-9a-f]*) latest="" ;;
	esac
}

# publish_again is for a site that is up as the choices ask: all that can be
# new is the code. It says which code is up and which the branch has now,
# what publishing takes, and asks. It is given the kind of certificate: 0
# for a real one.
publish_again() {
	local here_at
	code_of_the_site
	echo "O site já está no ar com estas opções. O que pode haver de novo é o código."
	if [ -n "$published" ] && [ "$published" = "$latest" ]; then
		echo "Ele está na mesma versão do GitHub (${latest:0:12}): não há nada novo a publicar."
	elif [ -n "$published" ] && [ -n "$latest" ]; then
		echo "  no ar:      versão ${published:0:12}"
		echo "  no GitHub:  versão ${latest:0:12}"
	elif [ -n "$latest" ]; then
		echo "O GitHub está na versão ${latest:0:12}. A máquina que está no ar foi feita antes de o menu"
		echo "anotar de que versão: não dá para saber se é a mesma."
	else
		# Without the branch, a new machine has nothing to build: the one
		# that is up is not taken down for it.
		echo "Não foi possível ler a versão que está no GitHub agora: sem internet, ou sem git. Sem ela"
		echo "uma máquina nova não teria o que montar, e por isso esta não é derrubada."
		return 1
	fi
	# What is on this computer and was not sent is not on GitHub, and is not
	# what a new machine builds.
	here_at="$(git -C "$here" rev-parse HEAD 2>/dev/null || true)"
	if [ -n "$here_at" ] && [ "$here_at" != "$latest" ]; then
		echo "Atenção: este computador está na versão ${here_at:0:12}, que não é a do GitHub. O que não foi"
		echo "enviado com git push não entra."
	fi
	if [ -n "$(git -C "$here" status --porcelain --untracked-files=no 2>/dev/null | head -n 1)" ]; then
		echo "Atenção: há mudanças neste computador sem commit. Elas não entram."
	fi
	echo
	echo "Publicar derruba a máquina e sobe outra: o site fica fora do ar de 10 a 15 minutos, e o que a"
	echo "observabilidade conta recomeça. O IP fixo, se houver, continua reservado."
	if [ -n "$domain" ] && [ "$1" = "0" ]; then
		echo "A máquina nova pede outro certificado, e o Let's Encrypt dá 5 por semana para o mesmo nome."
	fi
	if [ -n "$published" ] && [ "$published" = "$latest" ]; then
		confirmed "Derrubar e subir de novo assim mesmo?"
	else
		confirmed "Publicar o que está no GitHub?"
	fi
}

# bring_up goes by what the head of the menu has just read from AWS.
bring_up() {
	needs_aws || return
	echo
	# A fixed address is reserved for the names of a domain to lead to, and
	# only a site with a name is put at it: without the name, the machine
	# comes up elsewhere and the domain leads to nothing.
	if [ -z "$domain" ] && [ -n "$fixed_address" ]; then
		echo "Há um IP fixo reservado ($fixed_address), e as opções não têm o nome do site."
		echo "Sem o nome, a máquina sobe em outro IP, sem HTTPS, e o domínio que aponta para o IP fixo"
		echo "fica fora do ar."
		ask "Nome do site, sem www (Enter = subir sem nome assim mesmo): "
		case "$answer" in
		'' | -) ;;
		*)
			domain="$(printf '%s' "$answer" | tr '[:upper:]' '[:lower:]')"
			save_settings
			;;
		esac
		echo
	fi
	echo "Subir o site com estas opções:"
	describe_choices
	echo
	echo "A máquina custa enquanto existir, e leva de 10 a 15 minutos para ficar pronta."
	ask "s = subir   a = alterar as opções antes   Enter = voltar: "
	case "$answer" in
	a | A)
		change_choices
		echo
		confirmed "Subir agora?" || return
		;;
	s | S | sim) ;;
	*) return ;;
	esac
	echo
	# A test certificate is of a site with a name: without one, none is asked for.
	local kind="$test_certificate"
	[ -n "$domain" ] || kind="0"
	# The machine asks for its certificate, starts its server and sets its
	# end once, as it starts: one that is on cannot be given another name,
	# another size or another end. It is taken down first, and the fixed
	# address stays. Hours that could not be read are not held against it:
	# up.sh looks again, and says.
	local asked_keys replace="no"
	asked_keys="$(mark_of_keys)"
	if [ -n "$machine_state" ]; then
		if [ "$site_name" != "$domain" ] || [ "$machine_type" != "$machine" ] ||
			{ [ -n "$site_hours" ] && [ "$site_hours" != "$hours" ]; } || [ "$site_keys" != "$asked_keys" ]; then
			# The same keys in kind and not in value read the same in words.
			local other=""
			if [ "$site_keys" != "$asked_keys" ] && [ "${site_keys%%-*}" = "${asked_keys%%-*}" ]; then other=" (outras)"; fi
			echo "Já há uma máquina no ar, e ela não é a que as opções pedem:"
			echo "  no ar:   $(in_short "$site_name" "$machine_type" "$site_hours" "$site_keys")"
			echo "  pedida:  $(in_short "$domain" "$machine" "$hours" "$asked_keys")$other"
			echo "Uma máquina no ar não muda de nome, de tamanho, de prazo nem de chaves: é preciso derrubá-la"
			echo "e subir outra. O IP fixo, se houver, continua reservado."
			if [ -n "$domain" ] && [ "$kind" = "0" ]; then
				echo "A máquina nova pede outro certificado, e o Let's Encrypt dá 5 por semana para o mesmo nome."
			fi
			confirmed "Derrubar essa máquina e subir a nova?" || return
			replace="yes"
		elif [ "$machine_state" = "running" ] || [ "$machine_state" = "pending" ]; then
			# The machine that is up is the one asked for, and builds its code
			# once, as it starts: to publish what is new is to make another.
			if ! publish_again "$kind"; then
				echo
				echo "Nada foi feito: o site continua no ar como estava."
				return
			fi
			replace="yes"
		fi
	fi
	if [ "$replace" = "yes" ]; then
		echo
		keep_visits || return
		# The reminder stays through this: the site is coming back.
		if ! run_script down KEEP_REMINDER=1; then
			echo
			echo "A máquina não foi derrubada: nada foi subido. O que houve está dito acima."
			return
		fi
		echo
	fi
	if ! run_script up DOMAIN="$domain" INSTANCE_TYPE="$machine" HOURS_TO_LIVE="$hours" TEST_CERTIFICATE="$kind"; then
		if [ "$reminder_state" = "on" ]; then
			echo
			echo "O site não subiu, e o lembrete semanal continua ligado: a opção 11 desliga."
		fi
		return
	fi
	# The reminder goes with the site: turned on with it when there is an
	# address, and told of what the site is now when it was on already.
	if [ -n "$reminder_email" ]; then
		echo
		echo "O lembrete semanal por e-mail acompanha o site:"
		run_script reminder-on || true
	fi
}

take_down() {
	needs_aws || return
	echo
	echo "Derrubar o site: apaga a máquina, o disco e a regra de firewall."
	echo "O IP fixo, se houver, fica reservado, para as entradas do domínio continuarem valendo."
	confirmed "Derrubar?" || return
	echo
	keep_visits || return
	run_script down
}

# about_the_entries is said whenever the fixed address is given back: the
# names of the domain go on leading to it, and AWS hands it to the next one
# who asks for an address.
about_the_entries() {
	echo "IMPORTANTE: onde ficam os nomes do domínio (registro.br), apague as duas entradas do tipo A,"
	echo "a do nome e a do www. Enquanto existirem, o domínio aponta para um IP que a AWS pode entregar"
	echo "a outra pessoa, e quem o receber passa a responder no seu endereço."
}

give_back_address() {
	needs_aws || return
	look_up
	echo
	if [ -z "$fixed_address" ]; then
		echo "Não há IP fixo reservado para o site em $region."
		return
	fi
	echo "Devolver o IP fixo $fixed_address: ele deixa de ser cobrado."
	echo "O próximo IP será outro, e as entradas do domínio terão de ser refeitas."
	[ -z "$stack_status" ] || echo "O site está de pé nesse IP: ele é derrubado junto."
	echo
	about_the_entries
	echo
	ask "Para devolver, escreva a palavra devolver: "
	[ "$answer" = "devolver" ] || {
		echo "Nada foi feito."
		return
	}
	echo
	run_script down RELEASE_ADDRESS=1
}

# what_is_left looks, in the region, for all of the kinds of thing AWS charges
# for by the hour or by the month that a site like this one could have left:
# machines, disks, addresses and copies of disks. Not only those of the site:
# whatever is there is shown, so that nothing is found later on the bill.
what_is_left() {
	local machines disks addresses copies
	machines="$(aws --region "$region" ec2 describe-instances \
		--filters "Name=instance-state-name,Values=pending,running,stopping,stopped" \
		--query 'Reservations[].Instances[].[InstanceId, InstanceType, State.Name]' --output text 2>/dev/null || true)"
	disks="$(aws --region "$region" ec2 describe-volumes \
		--query 'Volumes[].[VolumeId, Size, State]' --output text 2>/dev/null || true)"
	addresses="$(aws --region "$region" ec2 describe-addresses \
		--query 'Addresses[].[PublicIp, AllocationId]' --output text 2>/dev/null || true)"
	copies="$(aws --region "$region" ec2 describe-snapshots --owner-ids self \
		--query 'Snapshots[].[SnapshotId, VolumeSize]' --output text 2>/dev/null || true)"
	if [ -z "$machines$disks$addresses$copies" ]; then
		echo "Em $region não há mais nada do tipo que este site usa: nenhuma máquina, nenhum disco,"
		echo "nenhum IP reservado, nenhuma cópia de disco."
		return 0
	fi
	echo "Em $region ainda existe o que segue. Não é do site (o que era dele foi apagado acima),"
	echo "mas custa: confira no console do EC2 se é seu e se ainda é preciso."
	[ -z "$machines" ] || printf 'máquinas:\n%s\n' "$machines" | sed '2,$s/^/  /'
	[ -z "$disks" ] || printf 'discos (GB):\n%s\n' "$disks" | sed '2,$s/^/  /'
	[ -z "$addresses" ] || printf 'IPs reservados:\n%s\n' "$addresses" | sed '2,$s/^/  /'
	[ -z "$copies" ] || printf 'cópias de disco (GB):\n%s\n' "$copies" | sed '2,$s/^/  /'
	return 1
}

remove_everything() {
	needs_aws || return
	look_up
	echo
	echo "Apagar da AWS tudo o que é do site, em $region:"
	echo "  - a máquina, o disco e a regra de firewall (a pilha $stack)"
	if [ -n "$fixed_address" ]; then
		echo "  - o IP fixo $fixed_address"
	else
		echo "  - o IP fixo, se houver (agora não há nenhum reservado)"
	fi
	echo "Depois disto o site não custa mais nada na AWS. Para voltar, é subir de novo e refazer as"
	echo "entradas do domínio com o IP novo."
	echo
	about_the_entries
	echo
	ask "Para apagar tudo, escreva a palavra apagar: "
	[ "$answer" = "apagar" ] || {
		echo "Nada foi feito."
		return
	}
	echo
	keep_visits || {
		echo "Nada foi feito."
		return
	}
	if ! run_script down RELEASE_ADDRESS=1; then
		echo
		echo "ATENÇÃO: nem tudo foi apagado; o que ficou está dito acima. Corrija e escolha esta opção de novo."
		return
	fi
	echo
	rule
	echo "Conferência: o que resta nesta região que a AWS cobra"
	rule
	what_is_left
	echo
	echo "O que isto não vê: outras regiões e outros serviços da conta. A opção 13 olha a conta inteira,"
	echo "em todas as regiões. A fatura mostra tudo o que a conta gasta: no console da AWS, em Billing"
	echo "and Cost Management, na página Bills."
	echo
	echo "Fora da AWS continuam: o registro do domínio (registro.br) e o repositório no GitHub."
	echo
	if confirmed "Sair também da conta da AWS neste computador (aws logout)?"; then
		busy=1
		aws logout 2>/dev/null || echo "(este AWS CLI não tem logout: não há sessão de login guardada)"
		busy=0
	fi
}

sign_in() {
	if ! have_aws; then
		echo "O AWS CLI não está instalado neste computador: a opção 7 instala."
		return
	fi
	echo
	echo "O navegador abre para você entrar com o mesmo usuário e senha do console da AWS."
	echo "Se perguntar a região, responda $region. A sessão vale por até 12 horas."
	echo
	busy=1
	if ! aws login --region "$region"; then
		echo
		echo "O login não se completou. Se o comando \"login\" não existe neste AWS CLI, ele é antigo:"
		echo "a opção 7 atualiza."
	fi
	busy=0
	echo
	if signed_in; then echo "Ligado à conta $account."; fi
}

# install_cli fetches the installer Amazon publishes for this system and
# runs it. It asks for the password of the computer, which is what lets
# anything be installed; it is asked by the system, not kept here.
install_cli() {
	echo
	if have_aws; then
		echo "Instalado agora: $(aws --version 2>&1)"
	else
		echo "O AWS CLI não está instalado."
	fi
	local system processor
	system="$(uname -s)"
	processor="$(uname -m)"
	case "$system" in
	Darwin | Linux) ;;
	*)
		echo "Não sei instalar neste sistema ($system). As instruções da Amazon estão em"
		echo "https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html"
		return
		;;
	esac
	local tool
	for tool in curl sudo; do
		command -v "$tool" >/dev/null 2>&1 || {
			echo "Falta o programa $tool neste computador."
			return
		}
	done
	echo "Vou baixar o instalador oficial, de awscli.amazonaws.com, e instalar a versão mais nova."
	echo "É só o AWS CLI: nada mais é instalado nem mudado neste computador."
	echo "O sistema vai pedir a senha deste computador."
	confirmed "Continuar?" || return
	local work
	work="$(mktemp -d "${TMPDIR:-/tmp}/aws-cli.XXXXXX")" || return
	busy=1
	if [ "$system" = "Darwin" ]; then
		if curl --fail --silent --show-error --location "https://awscli.amazonaws.com/AWSCLIV2.pkg" --output "$work/AWSCLIV2.pkg"; then
			# Who signed the package is shown before it is given the run of the machine.
			if command -v pkgutil >/dev/null 2>&1; then
				echo "Assinatura do pacote:"
				pkgutil --check-signature "$work/AWSCLIV2.pkg" 2>&1 | sed -n '1,6p' | sed 's/^/  /'
				if ! pkgutil --check-signature "$work/AWSCLIV2.pkg" 2>/dev/null | grep -qi "amazon web services"; then
					echo "ATENÇÃO: o pacote não aparece como assinado pela Amazon Web Services. Não instalei."
					rm -rf "$work"
					busy=0
					return
				fi
			fi
			sudo installer -pkg "$work/AWSCLIV2.pkg" -target / || echo "A instalação falhou."
		else
			echo "O instalador não pôde ser baixado."
		fi
	else
		case "$processor" in
		x86_64 | aarch64) ;;
		arm64) processor="aarch64" ;;
		*)
			echo "Não há instalador da Amazon para este processador ($processor)."
			rm -rf "$work"
			busy=0
			return
			;;
		esac
		command -v unzip >/dev/null 2>&1 || {
			echo "Falta o programa unzip neste computador."
			rm -rf "$work"
			busy=0
			return
		}
		if curl --fail --silent --show-error --location "https://awscli.amazonaws.com/awscli-exe-linux-$processor.zip" --output "$work/awscli.zip" &&
			unzip -q "$work/awscli.zip" -d "$work"; then
			sudo "$work/aws/install" --update || echo "A instalação falhou."
		else
			echo "O instalador não pôde ser baixado ou aberto."
		fi
	fi
	busy=0
	rm -rf "$work"
	hash -r 2>/dev/null || true
	echo
	if have_aws; then
		echo "Instalado agora: $(aws --version 2>&1)"
	else
		echo "O comando aws ainda não aparece: abra um terminal novo e veja com \"aws --version\"."
	fi
}

# --- the menu ----------------------------------------------------------------------------

load_settings
load_keys
while true; do
	echo
	head_of_menu
	rule
	cat <<'END'
  1) Ver a situação em detalhe (o que a máquina está fazendo)
  2) Subir o site
  3) Derrubar o site (o IP fixo fica reservado)
  4) Devolver o IP fixo
  5) APAGAR TUDO da AWS e conferir que não sobrou nada
  6) Entrar na conta da AWS (login)
  7) Instalar ou atualizar o AWS CLI
  8) Opções: nome do site, máquina, prazo
  9) Chaves: das visitas e dos tiles on-line
 10) Baixar as visitas contadas pelo site
 11) Lembrete semanal por e-mail: ligar ou desligar
 12) Ver o site neste computador, sem AWS
 13) Ver o que há na conta inteira da AWS, além do site
 14) Ver o que a conta gastou neste mês, por serviço (a consulta custa US$ 0,01)
  0) Sair
END
	ask "Escolha: "
	case "$answer" in
	1) show_status ;;
	2) bring_up ;;
	3) take_down ;;
	4) give_back_address ;;
	5) remove_everything ;;
	6) sign_in ;;
	7) install_cli ;;
	8)
		echo
		echo "Opções de agora:"
		describe_choices
		change_choices
		;;
	9) change_keys ;;
	10) fetch_visits ;;
	11) reminder_choice ;;
	12) view_here ;;
	13) show_account ;;
	14) show_bill ;;
	0 | q | Q | sair) exit 0 ;;
	'') continue ;;
	*) echo "Não há a opção \"$answer\"." ;;
	esac
	pause
done
