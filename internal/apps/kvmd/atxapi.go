package kvmd

import (
	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/plugins/atx"
	"github.com/pikvm/pikvmgo/internal/validators"
)

type atxAPI struct {
	atx atx.BaseAtx
}

func (a *App) registerATXAPI() {
	api := &atxAPI{atx: a.atx}
	srv := a.srv
	const authRequired = true
	const allowUSC = true

	srv.AddHTTP("GET", "/atx", authRequired, allowUSC, func(*gin.Context) (any, error) {
		return api.atx.GetState(), nil
	})
	srv.AddHTTP("POST", "/atx/power", authRequired, allowUSC, api.power)
	srv.AddHTTP("POST", "/atx/click", authRequired, allowUSC, api.click)
}

func (api *atxAPI) power(c *gin.Context) (any, error) {
	action, err := validators.ATXPowerAction(c.Query("action"))
	if err != nil {
		return nil, err
	}
	wait, err := atxWait(c)
	if err != nil {
		return nil, err
	}

	switch action.(string) {
	case "on":
		err = api.atx.PowerOn(wait)
	case "off":
		err = api.atx.PowerOff(wait)
	case "off_hard":
		err = api.atx.PowerOffHard(wait)
	case "reset_hard":
		err = api.atx.PowerResetHard(wait)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (api *atxAPI) click(c *gin.Context) (any, error) {
	button, err := validators.ATXButton(c.Query("button"))
	if err != nil {
		return nil, err
	}
	wait, err := atxWait(c)
	if err != nil {
		return nil, err
	}

	switch button.(string) {
	case "power":
		err = api.atx.ClickPower(wait)
	case "power_long":
		err = api.atx.ClickPowerLong(wait)
	case "reset":
		err = api.atx.ClickReset(wait)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func atxWait(c *gin.Context) (bool, error) {
	value, ok := c.GetQuery("wait")
	if !ok {
		return false, nil
	}
	parsed, err := validators.Bool(value)
	if err != nil {
		return false, err
	}
	return parsed.(bool), nil
}
