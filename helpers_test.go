package proxy

type fixedSelector struct {
	key, host string
}

func (s *fixedSelector) Select(host string) (string, bool) {
	s.host = host
	return s.key, s.key != ""
}
