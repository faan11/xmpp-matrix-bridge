package connector

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go.mau.fi/util/l10n"
	"go.mau.fi/util/random"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/status"

	"xmppmatrixbridge/pkg/xmppclient"
	"xmppmatrixbridge/pkg/xmppid"
)

const (
	LoginFlowIDPassword    = "password"
	LoginStepIDCredentials = "xmpp.login.credentials"
	LoginStepIDComplete    = "xmpp.login.complete"
)

var (
	msgFlowPasswordName        = L.Define("login.flow.password.name", "Password")
	msgFlowPasswordDescription = L.Define("login.flow.password.description", "Log in with your XMPP address and password")

	msgFieldJIDName            = L.Define("login.field.jid.name", "XMPP address")
	msgFieldJIDDescription     = L.Define("login.field.jid.description", "Your Jabber ID, like alice@example.org")
	msgFieldPasswordName       = L.Define("login.field.password.name", "Password")
	msgFieldHostName           = L.Define("login.field.host.name", "Server (optional)")
	msgFieldHostDescription    = L.Define("login.field.host.description", "Host or host:port to connect to. Leave empty to find the server through DNS.")
	msgStepCredentialsInstruct = L.Define("login.step.credentials.instructions", "Enter the address and password of your XMPP account")
	msgStepCompleteInstruct    = L.Define("login.step.complete.instructions", "Logged in as {jid}")
)

var (
	ErrInvalidJID = bridgev2.RespError{
		ErrCode:        mautrix.MInvalidParam.ErrCode,
		Err:            "Invalid XMPP address",
		StatusCode:     http.StatusBadRequest,
		LoginErrorKind: mautrix.LoginErrorKindUserInput,
	}
	ErrBadCredentials = bridgev2.RespError{
		ErrCode:        mautrix.MForbidden.ErrCode,
		Err:            "The XMPP server rejected the address or password",
		StatusCode:     http.StatusForbidden,
		LoginErrorKind: mautrix.LoginErrorKindUserInput,
	}
	ErrConnectFailed = bridgev2.RespError{
		ErrCode:    "M_UNKNOWN",
		Err:        "Failed to connect to the XMPP server",
		StatusCode: http.StatusBadGateway,
	}
)

func (xc *XMPPConnector) GetLoginFlows() []bridgev2.LoginFlow {
	return []bridgev2.LoginFlow{{
		Name:        msgFlowPasswordName.Message(),
		Description: msgFlowPasswordDescription.Message(),
		ID:          LoginFlowIDPassword,
	}}
}

func (xc *XMPPConnector) CreateLogin(ctx context.Context, user *bridgev2.User, flowID string) (bridgev2.LoginProcess, error) {
	if flowID != LoginFlowIDPassword {
		return nil, fmt.Errorf("unknown login flow %q", flowID)
	}
	return &PasswordLogin{Main: xc, User: user}, nil
}

type PasswordLogin struct {
	Main *XMPPConnector
	User *bridgev2.User
}

var _ bridgev2.LoginProcessUserInput = (*PasswordLogin)(nil)

func (pl *PasswordLogin) Start(ctx context.Context) (*bridgev2.LoginStep, error) {
	return &bridgev2.LoginStep{
		Type:         bridgev2.LoginStepTypeUserInput,
		StepID:       LoginStepIDCredentials,
		Instructions: msgStepCredentialsInstruct.Message(),
		UserInputParams: &bridgev2.LoginUserInputParams{
			Fields: []bridgev2.LoginInputDataField{{
				Type:        bridgev2.LoginInputFieldTypeUsername,
				ID:          "jid",
				Name:        msgFieldJIDName.Message(),
				Description: msgFieldJIDDescription.Message(),
				Validate: func(s string) (string, error) {
					j, err := xmppid.ParseBareJID(s)
					if err != nil {
						return "", err
					}
					return j.String(), nil
				},
			}, {
				Type: bridgev2.LoginInputFieldTypePassword,
				ID:   "password",
				Name: msgFieldPasswordName.Message(),
			}, {
				Type:        bridgev2.LoginInputFieldTypeDomain,
				ID:          "host",
				Name:        msgFieldHostName.Message(),
				Description: msgFieldHostDescription.Message(),
				Optional:    true,
			}},
		},
	}, nil
}

func (pl *PasswordLogin) Cancel() {}

func (pl *PasswordLogin) SubmitUserInput(ctx context.Context, input map[string]string) (*bridgev2.LoginStep, error) {
	addr, err := xmppid.ParseBareJID(input["jid"])
	if err != nil {
		return nil, ErrInvalidJID.WithMessage("Invalid XMPP address: %v", err)
	}
	meta := &xmppid.UserLoginMetadata{
		Password: input["password"],
		Resource: pl.Main.Config.Resource + "." + random.String(6),
		Host:     input["host"],
	}

	// Check the credentials before saving anything.
	dialCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := xmppclient.Dial(dialCtx, addr, meta.Password, pl.Main.dialConfig(meta), pl.Main.identity(), pl.User.Log)
	if errors.Is(err, xmppclient.ErrAuth) {
		return nil, ErrBadCredentials
	} else if err != nil {
		return nil, ErrConnectFailed.WithMessage("Failed to connect to the XMPP server: %v", err)
	}
	_ = conn.Close()

	ul, err := pl.User.NewLogin(ctx, &database.UserLogin{
		ID:         xmppid.MakeUserLoginID(addr),
		RemoteName: addr.String(),
		RemoteProfile: status.RemoteProfile{
			Username: addr.String(),
		},
		Metadata: meta,
	}, &bridgev2.NewLoginParams{
		DeleteOnConflict: true,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to save login: %w", err)
	}
	ul.Client.Connect(ul.Log.WithContext(pl.Main.Bridge.BackgroundCtx))

	return &bridgev2.LoginStep{
		Type:         bridgev2.LoginStepTypeComplete,
		StepID:       LoginStepIDComplete,
		Instructions: msgStepCompleteInstruct.Render(l10n.Params{"jid": addr.String()}),
		CompleteParams: &bridgev2.LoginCompleteParams{
			UserLoginID: ul.ID,
			UserLogin:   ul,
		},
	}, nil
}
