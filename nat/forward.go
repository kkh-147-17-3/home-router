package nat

import (
	"context"
	"fmt"
	"home-router/internal/config"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"
)

const chainName = "HOME-ROUTER"

func Enable(wanIface, lanIface string) error {
	// 1. IP 포워딩 활성화
	err := os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0644)
	if err != nil {
		return err
	}

	// 2. 커스텀 체인 생성 (Docker FORWARD DROP 정책 우회)
	exec.Command("iptables", "-N", chainName).Run()
	exec.Command("iptables", "-F", chainName).Run()

	// FORWARD 체인 맨 앞에 커스텀 체인으로 점프
	exec.Command("iptables", "-D", "FORWARD", "-j", chainName).Run()
	err = exec.Command("iptables", "-I", "FORWARD", "1", "-j", chainName).Run()
	if err != nil {
		return fmt.Errorf("Could not add FORWARD jump to %s: %w", chainName, err)
	}

	// 3. LAN → WAN 포워딩 허용
	err = exec.Command("iptables", "-A", chainName,
		"-i", lanIface, "-o", wanIface, "-j", "ACCEPT").Run()
	if err != nil {
		return fmt.Errorf("Could not add LAN to WAN FORWARD rule: %w", err)
	}

	// 4. WAN → LAN 응답 트래픽 허용 (RELATED,ESTABLISHED)
	err = exec.Command("iptables", "-A", chainName,
		"-i", wanIface, "-o", lanIface,
		"-m", "state", "--state", "RELATED,ESTABLISHED",
		"-j", "ACCEPT").Run()
	if err != nil {
		return fmt.Errorf("Could not add WAN to LAN FORWARD rule: %w", err)
	}

	// 4-1. LAN → LAN 포워딩 허용 (Hairpin NAT)
	err = exec.Command("iptables", "-A", chainName,
		"-i", lanIface, "-o", lanIface, "-j", "ACCEPT").Run()
	if err != nil {
		return fmt.Errorf("Could not add LAN to LAN FORWARD rule: %w", err)
	}

	// 5. MASQUERADE (NAT)
	exec.Command("iptables", "-t", "nat", "-D", "POSTROUTING",
		"-o", wanIface, "-j", "MASQUERADE").Run()
	err = exec.Command("iptables", "-t", "nat", "-A", "POSTROUTING",
		"-o", wanIface, "-j", "MASQUERADE").Run()
	if err != nil {
		return fmt.Errorf("Could not add MASQUERADE rule: %w", err)
	}

	// 6. INPUT: LAN에서 라우터로의 트래픽 허용
	exec.Command("iptables", "-D", "INPUT", "-i", lanIface, "-j", "ACCEPT").Run()
	err = exec.Command("iptables", "-I", "INPUT", "-i", lanIface, "-j", "ACCEPT").Run()
	if err != nil {
		return fmt.Errorf("Could not add INPUT rule: %w", err)
	}

	// 7. TCP MSS Clamping (MTU 불일치로 인한 패킷 드랍 방지)
	exec.Command("iptables", "-t", "mangle", "-D", "FORWARD",
		"-p", "tcp", "--tcp-flags", "SYN,RST", "SYN",
		"-j", "TCPMSS", "--clamp-mss-to-pmtu").Run()
	err = exec.Command("iptables", "-t", "mangle", "-A", "FORWARD",
		"-p", "tcp", "--tcp-flags", "SYN,RST", "SYN",
		"-j", "TCPMSS", "--clamp-mss-to-pmtu").Run()
	if err != nil {
		return fmt.Errorf("Could not add MSS clamping rule: %w", err)
	}

	return nil
}

func renderRules(c *config.Config, wan, ip string) (string, error) {
	p, err := netip.ParsePrefix(c.Network.Lan.Subnet)
	if err != nil {
		return "", err
	}
	if ip != "" {
		if a, e := netip.ParseAddr(ip); e != nil || !a.Is4() {
			return "", fmt.Errorf("invalid WAN address")
		}
	}
	if wan == "" || strings.ContainsAny(wan, " \t\r\n\"") {
		return "", fmt.Errorf("invalid interface")
	}
	var b strings.Builder
	b.WriteString("*nat\n:HR-DNAT - [0:0]\n:HR-SNAT - [0:0]\n-F HR-DNAT\n-F HR-SNAT\n")
	for _, f := range c.PortForwarding {
		fmt.Fprintf(&b, "-A HR-DNAT -i %s -p %s --dport %d -j DNAT --to-destination %s:%d\n", wan, f.Protocol, f.ExternalPort, f.InternalIP, f.InternalPort)
		if ip != "" {
			fmt.Fprintf(&b, "-A HR-DNAT -s %s -d %s -p %s --dport %d -j DNAT --to-destination %s:%d\n", p.Masked(), ip, f.Protocol, f.ExternalPort, f.InternalIP, f.InternalPort)
			fmt.Fprintf(&b, "-A HR-SNAT -s %s -d %s -p %s --dport %d -m conntrack --ctstate DNAT -j MASQUERADE\n", p.Masked(), f.InternalIP, f.Protocol, f.InternalPort)
		}
	}
	b.WriteString("COMMIT\n*filter\n:HR-SERVICES - [0:0]\n-F HR-SERVICES\n")
	for _, f := range c.PortForwarding {
		fmt.Fprintf(&b, "-A HR-SERVICES -i %s -p %s -d %s --dport %d -m conntrack --ctstate DNAT -j ACCEPT\n", wan, f.Protocol, f.InternalIP, f.InternalPort)
	}
	b.WriteString("COMMIT\n")
	return b.String(), nil
}

// Apply replaces only router-owned chains. A complete table is committed at once.
// The caller restores the previous snapshot on a failure between tables.
func Apply(c *config.Config, wan, ip string) error {
	rules, err := renderRules(c, wan, ip)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, test := range []bool{true, false} {
		args := []string{"--wait", "3", "--noflush"}
		if test {
			args = append(args, "--test")
		}
		cmd := exec.CommandContext(ctx, "iptables-restore", args...)
		cmd.Stdin = strings.NewReader(rules)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("apply firewall rules: %w", err)
		}
	}
	for _, j := range [][3]string{{"filter", chainName, "HR-SERVICES"}, {"nat", "POSTROUTING", "HR-SNAT"}, {"nat", "PREROUTING", "HR-DNAT"}} {
		run := func(op string) error {
			return exec.CommandContext(ctx, "iptables", "-w", "2", "-t", j[0], op, j[1], "-j", j[2]).Run()
		}
		if run("-C") != nil {
			if err := run("-I"); err != nil {
				return err
			}
		}
		if err := run("-C"); err != nil {
			return err
		}
	}
	return nil
}
