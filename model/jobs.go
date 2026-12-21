package model

type JobName string

func (j JobName) String() string {
	return string(j)
}
