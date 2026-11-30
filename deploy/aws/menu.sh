#!/usr/bin/env bash
#
# One screen for the site on AWS: what is up there, what is being paid for,
# and the things to do about it, chosen by number. It does nothing to AWS
# that the three scripts beside it do not do: it asks, calls them and shows
# what they say. Its fifth choice removes from AWS all that the site has
# there, the fixed address included, and then looks for anything that is
# left and could cost: the one to use when the site is not needed any more.
#
#   bash deploy/aws/menu.sh
#
# What it says is in Portuguese, the language of who it was made for; what
# the scripts it calls say is in English, as everywhere in this repository.
#
# The choices made here (the name of the site, the machine, the hours) are
# kept from one time to the next in ~/.portfolio-geo-aws, a file of
# NAME=value lines that can be removed at any time. Nothing secret goes in it.
#
# Environment:
#   AWS_REGION   where the site is          (default: sa-east-1)
#   STACK        name of the stack          (default: portfolio-geo)
#   PORTFOLIO_GEO_SETTINGS   another file for the choices (default: ~/.portfolio-geo-aws)
#
# It runs with the bash of macOS, which is an old one: nothing here needs a
# newer one.

set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"
settings_file="${PORTFOLIO_GEO_SETTINGS:-$HOME/.portfolio-geo-aws}"

# The choices, as they are before any is made. The machine is the smallest
# one the site was brought up on. The hours are those after which the
# machine ends itself; with 0 it does not, and stays until it is taken down.
domain=""
machine="t4g.small"
hours="6"
test_certificate="0"

# --- small things ---------------------------------------------------------------------

rule() { echo "------------------------------------------------------------------------"; }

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
fixed_address=""
fixed_allocation=""
look_up() {
	stack_status="" machine_state="" machine_type="" site_url="" site_name="" site_hours="" fixed_address="" fixed_allocation=""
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
		paying="a máquina"
	else
		echo " Site:     fora do ar; a máquina já se desligou e ficou só a pilha vazia, que não custa (a opção 3 limpa)"
	fi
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
	env "$@" bash "$here/$script.sh"
	local status=$?
	busy=0
	return $status
}

show_status() {
	needs_aws || return
	run_script status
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

# in_short says a site in one line: its name, its machine and its end.
in_short() {
	local name="$1" end="sem prazo"
	[ -n "$name" ] || name="sem nome"
	case "$3" in
	0) ;;
	'') end="prazo não lido" ;;
	*) end="desliga-se em $3 horas" ;;
	esac
	echo "$name, $2, $end"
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
	if [ -n "$machine_state" ] && { [ "$site_name" != "$domain" ] || [ "$machine_type" != "$machine" ] ||
		{ [ -n "$site_hours" ] && [ "$site_hours" != "$hours" ]; }; }; then
		echo "Já há uma máquina no ar, e ela não é a que as opções pedem:"
		echo "  no ar:   $(in_short "$site_name" "$machine_type" "$site_hours")"
		echo "  pedida:  $(in_short "$domain" "$machine" "$hours")"
		echo "Uma máquina no ar não muda de nome, de tamanho nem de prazo: é preciso derrubá-la e subir"
		echo "outra. O IP fixo, se houver, continua reservado."
		if [ -n "$domain" ] && [ "$kind" = "0" ]; then
			echo "A máquina nova pede outro certificado, e o Let's Encrypt dá 5 por semana para o mesmo nome."
		fi
		confirmed "Derrubar essa máquina e subir a nova?" || return
		echo
		if ! run_script down; then
			echo
			echo "A máquina não foi derrubada: nada foi subido. O que houve está dito acima."
			return
		fi
		echo
	fi
	run_script up DOMAIN="$domain" INSTANCE_TYPE="$machine" HOURS_TO_LIVE="$hours" TEST_CERTIFICATE="$kind"
}

take_down() {
	needs_aws || return
	echo
	echo "Derrubar o site: apaga a máquina, o disco e a regra de firewall."
	echo "O IP fixo, se houver, fica reservado, para as entradas do domínio continuarem valendo."
	confirmed "Derrubar?" || return
	echo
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
	echo "O que isto não vê: outras regiões e outros serviços da conta. A fatura mostra tudo o que a"
	echo "conta gasta: no console da AWS, em Billing and Cost Management, na página Bills."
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
	0 | q | Q | sair) exit 0 ;;
	'') continue ;;
	*) echo "Não há a opção \"$answer\"." ;;
	esac
	pause
done
