package jira

import (
	"context"
	"log"

	"omixor-core/model"
	"omixor-core/service"
)

// 附件:圖片(png、jpg、gif、webp)從「和連線網址同一主機」的網址下載,存成 omixor 附件(Service.ImportAttachment:大小、類型、副檔名由核心檢查),
// 內文的圖片參照換成 /api/attachments/<id>。其他檔案、別的主機的網址、下載失敗:圖片連回 Jira(同主機才連;別的主機的網址整個忽略)。
// 附件 id 用「來源(Jira 網址 + 附件 id)」算,和舊 console 同一個算法:再匯入時已經有就不重下載,舊 console 匯進來的圖也認得。
//
// 上限:每筆 Issue 最多處理 maxAttachmentsPerIssue 個附件、每次呼叫最多下載 maxDownloadsPerCall 張(超過的只連回 Jira);單張不超過 service.MaxAttachment。

const (
	maxAttachmentsPerIssue = 20
	maxDownloadsPerCall    = 100
	attachmentURLPrefix    = "/api/attachments/"
)

var imageMimes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// attacher 一次匯入共用的附件處理(下載次數是整次呼叫共用的額度)
type attacher struct {
	c         *session
	svc       *service.Service
	p         *model.Principal
	org, base string
	downloads int // 已下載張數
	images    int // 存好或本來就有的圖片張數(結果的 images)
}

func attachmentURL(id string) string { return attachmentURLPrefix + id }

func seedOf(base string, id flex) string { return "jira:" + base + ":" + string(id) }

// find 這個來源以前存過的圖;沒有回空字串
func (a *attacher) find(seed string) string {
	for _, mime := range imageMimes {
		id := service.AttachmentID([]byte(seed), mime)
		if _, _, err := a.svc.GetAttachment(a.p, a.org, id); err == nil {
			return id
		}
	}
	return ""
}

// download 下載同主機的附件內容(只有這裡會帶憑證;Cloud 轉址到 media 主機時 egress 會拿掉憑證標頭)
func (a *attacher) download(ctx context.Context, u string) ([]byte, error) {
	r, err := a.c.fetch(ctx, a.c.media, u, "*/*")
	if err != nil {
		return nil, err
	}
	if !r.OK() {
		return nil, statusErr(r.Status)
	}
	return r.Body, nil
}

// resolve 一筆 Issue 的附件:回傳處理過的清單與用到的 omixor 附件 id。ctx 到期回錯誤(其他失敗只讓那個附件改成連結)
func (a *attacher) resolve(ctx context.Context, raws []rawAttachment) ([]att, []string, error) {
	var out []att
	var ids []string
	if len(raws) > maxAttachmentsPerIssue {
		raws = raws[:maxAttachmentsPerIssue]
	}
	for _, m := range raws {
		if m.Filename == "" {
			continue
		}
		link, ok := a.c.sameHostHTTPS(m.Content)
		if !ok { // 別的主機(或不是 https)的網址:不下載、不連結
			continue
		}
		at := att{name: m.Filename, url: link}
		if id, err := a.image(ctx, m); err != nil {
			return nil, nil, err
		} else if id != "" {
			at.url, at.image = attachmentURL(id), true
			ids = append(ids, id)
			a.images++
		}
		out = append(out, at)
	}
	return out, ids, nil
}

// image 圖片附件存成 omixor 附件,回傳 id;不是圖片、太大、額度用完、失敗都回空字串(只有 ctx 到期回錯誤)
func (a *attacher) image(ctx context.Context, m rawAttachment) (string, error) {
	if !service.AttachmentTypeAllowed(m.MimeType) || m.Size > service.MaxAttachment || m.ID == "" {
		return "", nil
	}
	seed := seedOf(a.base, m.ID)
	if id := a.find(seed); id != "" {
		return id, nil
	}
	if a.downloads >= maxDownloadsPerCall {
		return "", nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	a.downloads++
	link, _ := a.c.sameHostHTTPS(m.Content)
	data, err := a.download(ctx, link)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", nil
	}
	id := service.AttachmentID([]byte(seed), service.AttachmentType(data))
	if err := a.svc.ImportAttachment(a.p, a.org, id, data); err != nil { // 不是圖片時 id 是空的,核心回它的錯誤
		log.Printf("Jira 圖片 %s 存不起來,改連回 Jira:%v", m.Filename, err)
		return "", nil
	}
	return id, nil
}
