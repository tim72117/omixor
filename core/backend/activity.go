package backend

import "omixor-core/model"

// 動態牆的操作:Unsupported、Local(核心 service)、Remote(core/client)。介面宣告在 backend.go。

func (Unsupported) ListActivity(string, model.ActivityQuery) (*model.ActivityPage, error) {
	return nil, errUnsupported
}
func (Unsupported) PostActivity(string, model.ActivityInput) (*model.ActivityItem, error) {
	return nil, errUnsupported
}

func (l *Local) ListActivity(org string, q model.ActivityQuery) (*model.ActivityPage, error) {
	l.ensureOrg(org)
	return l.Svc.ListActivity(l.P, org, q)
}

func (l *Local) PostActivity(org string, in model.ActivityInput) (*model.ActivityItem, error) {
	l.ensureOrg(org)
	return l.Svc.PostActivity(l.P, org, in)
}

func (r *Remote) ListActivity(org string, q model.ActivityQuery) (*model.ActivityPage, error) {
	x, err := r.Client().ListActivity(r.org(org), q)
	if err != nil {
		return nil, wrap(err)
	}
	return x, nil
}

func (r *Remote) PostActivity(org string, in model.ActivityInput) (*model.ActivityItem, error) {
	x, err := r.Client().PostActivity(r.org(org), in)
	if err != nil {
		return nil, wrap(err)
	}
	return x, nil
}
