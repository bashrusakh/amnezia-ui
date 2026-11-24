package clients

import (
	"archive/zip"
	"bytes"
	"context"
	"sort"
	"strings"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/store"
)

// ZipFileName — детерминированное имя архива со всеми конфигами (§4.3).
const ZipFileName = "amnezia-clients.zip"

// ConfFile — текст конфига и имя файла скачивания.
type ConfFile struct {
	FileName string
	Content  string
}

// exporter — общая часть всех экспортов: серверный конфиг, endpoint, DNS и
// ключи сервера читаются один раз на запрос.
type exporter struct {
	params    map[string]string
	subnet    string
	host      string
	port      string
	dns1      string
	dns2      string
	serverPub string
	psk       string
}

func (s *Service) newExporter() (*exporter, error) {
	_, params, err := s.loadConf()
	if err != nil {
		return nil, err
	}
	host, port, err := s.endpoint(params)
	if err != nil {
		return nil, err
	}
	dns1, dns2, err := s.dnsServers()
	if err != nil {
		return nil, err
	}
	serverPub, err := s.rt.ServerPublicKey()
	if err != nil {
		return nil, err
	}
	psk, err := s.rt.ServerPSK()
	if err != nil {
		return nil, err
	}
	return &exporter{
		params:    params,
		subnet:    strings.TrimSpace(params["Address"]),
		host:      host,
		port:      port,
		dns1:      dns1,
		dns2:      dns2,
		serverPub: serverPub,
		psk:       psk,
	}, nil
}

// endpoint — действующий endpoint панели: настройка store
// (store.KeyServerEndpoint), а при её отсутствии — начальное значение из
// SERVER_ENDPOINT env. host пуст → экспорт недоступен (§4.3 требует Endpoint
// клиента). Порт: override endpoint:port, иначе ListenPort серверного конфига.
func (s *Service) endpoint(params map[string]string) (host, port string, err error) {
	raw := s.endpointDefault
	if v, ok, err := s.st.GetSetting(store.KeyServerEndpoint); err != nil {
		return "", "", err
	} else if ok {
		raw = v
	}
	host, port, err = splitEndpoint(raw)
	if err != nil {
		return "", "", err
	}
	if host == "" {
		return "", "", ErrEndpointUnset
	}
	if port == "" {
		port = strings.TrimSpace(params["ListenPort"])
	}
	if port == "" {
		return "", "", ErrEndpointUnset
	}
	return host, port, nil
}

// dnsServers — DNS клиентских конфигов из настройки панели
// (store.KeyServerDNS, "ip1, ip2"). Пусто/отсутствует → пустые значения, а
// дефолты официального клиента (8.8.8.8/8.8.4.4) подставляет сам рендер
// (awg.RenderClientConf, §11.3).
func (s *Service) dnsServers() (string, string, error) {
	raw, ok, err := s.st.GetSetting(store.KeyServerDNS)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", nil
	}
	parts := strings.Split(raw, ",")
	dns1 := strings.TrimSpace(parts[0])
	dns2 := ""
	if len(parts) > 1 {
		dns2 = strings.TrimSpace(parts[1])
	}
	return dns1, dns2, nil
}

// confFor — клиентский .conf из upstream-шаблона (та же семантика подстановки,
// что scripts/replace-vars.sh; см. awg.RenderClientConf). DNS берётся из
// настроек панели; пусто → дефолты официального клиента (§11.3).
func (e *exporter) confFor(c store.Client) (string, error) {
	return awg.RenderClientConf(awg.ClientConfInput{
		ClientIP:         c.VPNIP,
		ClientPrivateKey: c.PrivateKey,
		ServerPublicKey:  e.serverPub,
		ServerPSK:        e.psk,
		EndpointHost:     e.host,
		EndpointPort:     e.port,
		DNS1:             e.dns1,
		DNS2:             e.dns2,
		ServerParams:     e.params,
	})
}

// ClientConf — содержимое .conf клиента; имя файла — официальное
// «AmneziaWG native format» (docs.amnezia.org, share-connection).
// Доступно и для отключённого клиента: ключи и параметры остаются прежними.
func (s *Service) ClientConf(ctx context.Context, id string) (ConfFile, error) {
	_ = ctx // рендер синхронный; ctx — для единообразия API и будущих проверок
	if err := validID(id); err != nil {
		return ConfFile{}, err
	}
	c, found, err := s.st.GetClient(id)
	if err != nil {
		return ConfFile{}, err
	}
	if !found {
		return ConfFile{}, store.ErrClientNotFound
	}
	e, err := s.newExporter()
	if err != nil {
		return ConfFile{}, err
	}
	text, err := e.confFor(c)
	if err != nil {
		return ConfFile{}, err
	}
	return ConfFile{FileName: ConfFileName, Content: text}, nil
}

// VPNURL — ссылка vpn:// для поля вставки официального Amnezia Client (§4.3):
// payload несёт метаданные container/protocol_version, которых нет у голого
// .conf. Содержимое — секрет (приватный ключ/PSK): в логи не пишется.
func (s *Service) VPNURL(ctx context.Context, id string) (string, error) {
	_ = ctx
	if err := validID(id); err != nil {
		return "", err
	}
	c, found, err := s.st.GetClient(id)
	if err != nil {
		return "", err
	}
	if !found {
		return "", store.ErrClientNotFound
	}
	e, err := s.newExporter()
	if err != nil {
		return "", err
	}
	text, err := e.confFor(c)
	if err != nil {
		return "", err
	}
	return awg.VPNExport{
		Description:      c.Name,
		HostName:         e.host,
		Port:             e.port,
		ServerParams:     e.params,
		Subnet:           e.subnet,
		ClientConf:       text,
		ClientIP:         c.VPNIP,
		ClientPrivateKey: c.PrivateKey,
		ClientPublicKey:  c.PublicKey,
		ServerPublicKey:  e.serverPub,
		PresharedKey:     e.psk,
	}.URL()
}

// ZIP — архив .conf ВСЕХ клиентов (§4.3), детерминированный: сортировка по
// client_id, имена `<slug>-<id8>-amnezia_for_awg.conf` (уникальны при
// совпадении имён), время файла = CreatedAt клиента ⇒ одинаковое состояние
// store даёт одинаковые байты архива.
func (s *Service) ZIP(ctx context.Context) ([]byte, error) {
	_ = ctx
	clients, err := s.st.ListClients()
	if err != nil {
		return nil, err
	}
	sort.Slice(clients, func(i, j int) bool { return clients[i].ID < clients[j].ID })

	e, err := s.newExporter()
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, c := range clients {
		text, err := e.confFor(c)
		if err != nil {
			return nil, err
		}
		hdr := &zip.FileHeader{Name: zipEntryName(c), Method: zip.Deflate}
		hdr.Modified = c.CreatedAt
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(text)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// zipEntryName — "<slug>-<id8>-amnezia_for_awg.conf".
func zipEntryName(c store.Client) string {
	id := c.ID
	if len(id) > 8 {
		id = id[:8]
	}
	return slug(c.Name) + "-" + id + "-" + ConfFileName
}

// slug — детерминированное ASCII-имя файла: [A-Za-z0-9._-], прочие символы
// (в т.ч. кириллица и управляющие, отвергнутые валидацией) → "-", без
// повторов/краёв; пусто → "client".
func slug(v string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range v {
		keep := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-'
		if !keep {
			if b.Len() == 0 || lastDash {
				lastDash = true
				continue
			}
			b.WriteByte('-')
			lastDash = true
			continue
		}
		b.WriteRune(r)
		lastDash = false
		if b.Len() >= 40 {
			break
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "client"
	}
	return out
}
