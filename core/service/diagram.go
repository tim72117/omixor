package service

import "omixor-core/model"

// CheckDiagramRender 圖表渲染(POST /api/orgs/{org}/diagram/render)的權限:組織成員(伺服器管理員視同成員);角色憑證不行。
// 渲染本身是純函式(core/api/diagram.go),不讀寫資料,所以 service 只負責這個檢查
func (s *Service) CheckDiagramRender(p *model.Principal, org string) error {
	_, err := s.orgRole(p, org)
	return err
}
