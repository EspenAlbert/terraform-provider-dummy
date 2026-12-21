package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// woPatchResource models a resource that updates with PATCH, such as
// mongodbatlas_stream_connection_api. Each version sits next to the attribute
// that holds the secret and is named after it:
//
//   - password_wo_version: the root secret password_wo.
//   - authentication_wo_version: every secret in authentication.
//   - databricks.authentication_wo_version: the secret in
//     databricks.authentication, next to the nearest object.
//
// An update sends the secrets behind a version only when that version changed.
type woPatchResource struct {
	api *fakeAPI
}

type woPatchModel struct {
	ID                      types.String       `tfsdk:"id"`
	Name                    types.String       `tfsdk:"name"`
	PasswordWo              types.String       `tfsdk:"password_wo"`
	PasswordWoVersion       types.Int64        `tfsdk:"password_wo_version"`
	Authentication          *woPatchAuth       `tfsdk:"authentication"`
	AuthenticationWoVersion types.Int64        `tfsdk:"authentication_wo_version"`
	Databricks              *woPatchDatabricks `tfsdk:"databricks"`
}

type woPatchAuth struct {
	Mechanism  types.String `tfsdk:"mechanism"`
	Username   types.String `tfsdk:"username"`
	PasswordWo types.String `tfsdk:"password_wo"`
	SslKeyWo   types.String `tfsdk:"ssl_key_wo"`
}

type woPatchDatabricks struct {
	Workspace               types.String     `tfsdk:"workspace"`
	Authentication          *woPatchDbxCreds `tfsdk:"authentication"`
	AuthenticationWoVersion types.Int64      `tfsdk:"authentication_wo_version"`
}

type woPatchDbxCreds struct {
	ClientID       types.String `tfsdk:"client_id"`
	ClientSecretWo types.String `tfsdk:"client_secret_wo"`
}

func NewWoPatchResource() resource.Resource { return &woPatchResource{} }

func (r *woPatchResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_wo_patch"
}

// siblingVersion points a write-only attribute at the version next to the
// attribute that holds it. depth is 0 for a root secret (password_wo ->
// password_wo_version) and 1 for a secret inside an object (authentication.
// password_wo -> authentication_wo_version, a sibling of authentication).
func siblingVersion(name string, depth int) []validator.String {
	expr := path.MatchRelative().AtParent()
	for range depth {
		expr = expr.AtParent()
	}
	return []validator.String{stringvalidator.AlsoRequires(expr.AtName(name + "_wo_version"))}
}

func (r *woPatchResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name":                schema.StringAttribute{Required: true},
			"password_wo":         writeOnlyString(siblingVersion("password", 0)),
			"password_wo_version": schema.Int64Attribute{Optional: true},
			"authentication": schema.SingleNestedAttribute{
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"mechanism":   schema.StringAttribute{Required: true},
					"username":    schema.StringAttribute{Optional: true},
					"password_wo": writeOnlyString(siblingVersion("authentication", 1)),
					"ssl_key_wo":  writeOnlyString(siblingVersion("authentication", 1)),
				},
			},
			"authentication_wo_version": schema.Int64Attribute{Optional: true},
			"databricks": schema.SingleNestedAttribute{
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"workspace": schema.StringAttribute{Required: true},
					"authentication": schema.SingleNestedAttribute{
						Optional: true,
						Attributes: map[string]schema.Attribute{
							"client_id":        schema.StringAttribute{Required: true},
							"client_secret_wo": writeOnlyString(siblingVersion("authentication", 1)),
						},
					},
					"authentication_wo_version": schema.Int64Attribute{Optional: true},
				},
			},
		},
	}
}

func (r *woPatchResource) Configure(_ context.Context, _ resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	api, err := newFakeAPI()
	if err != nil {
		resp.Diagnostics.AddError("Fake API not configured", err.Error())
		return
	}
	r.api = api
}

// sendSecrets says which versions changed. A create sends every secret.
type sendSecrets struct {
	password, authentication, databricks bool
}

func changedVersions(plan, state *woPatchModel) sendSecrets {
	send := sendSecrets{
		password:       !plan.PasswordWoVersion.Equal(state.PasswordWoVersion),
		authentication: !plan.AuthenticationWoVersion.Equal(state.AuthenticationWoVersion),
	}
	if plan.Databricks != nil {
		before := types.Int64Null()
		if state.Databricks != nil {
			before = state.Databricks.AuthenticationWoVersion
		}
		send.databricks = !plan.Databricks.AuthenticationWoVersion.Equal(before)
	}
	return send
}

func setSecret(body map[string]any, key string, value types.String, send bool) {
	if send && !value.IsNull() {
		body[key] = value.ValueString()
	}
}

// patchBody sends every non-secret value from the plan, and only the secrets
// whose version changed, from config. A missing key keeps the stored secret.
func patchBody(plan, config *woPatchModel, send sendSecrets) map[string]any {
	body := map[string]any{"name": plan.Name.ValueString()}
	setSecret(body, "password", config.PasswordWo, send.password)
	if plan.Authentication != nil && config.Authentication != nil {
		auth := map[string]any{"mechanism": plan.Authentication.Mechanism.ValueString()}
		if !plan.Authentication.Username.IsNull() {
			auth["username"] = plan.Authentication.Username.ValueString()
		}
		setSecret(auth, "password", config.Authentication.PasswordWo, send.authentication)
		setSecret(auth, "ssl_key", config.Authentication.SslKeyWo, send.authentication)
		body["authentication"] = auth
	}
	if plan.Databricks != nil && config.Databricks != nil {
		dbx := map[string]any{"workspace": plan.Databricks.Workspace.ValueString()}
		if plan.Databricks.Authentication != nil && config.Databricks.Authentication != nil {
			creds := map[string]any{"client_id": plan.Databricks.Authentication.ClientID.ValueString()}
			setSecret(creds, "client_secret", config.Databricks.Authentication.ClientSecretWo, send.databricks)
			dbx["authentication"] = creds
		}
		body["databricks"] = dbx
	}
	return body
}

func nullPatchWriteOnly(m *woPatchModel) {
	m.PasswordWo = types.StringNull()
	if m.Authentication != nil {
		m.Authentication.PasswordWo = types.StringNull()
		m.Authentication.SslKeyWo = types.StringNull()
	}
	if m.Databricks != nil && m.Databricks.Authentication != nil {
		m.Databricks.Authentication.ClientSecretWo = types.StringNull()
	}
}

func (r *woPatchResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config woPatchModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = types.StringValue("patch-" + plan.Name.ValueString())
	all := sendSecrets{password: true, authentication: true, databricks: true}
	if _, err := r.api.call("POST", plan.ID.ValueString(), patchBody(&plan, &config, all)); err != nil {
		resp.Diagnostics.AddError("POST failed", err.Error())
		return
	}
	nullPatchWriteOnly(&plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *woPatchResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, config, state woPatchModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := patchBody(&plan, &config, changedVersions(&plan, &state))
	if _, err := r.api.call("PATCH", plan.ID.ValueString(), body); err != nil {
		resp.Diagnostics.AddError("PATCH failed", err.Error())
		return
	}
	nullPatchWriteOnly(&plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read refreshes the non-secret values from the API. Versions stay as in state.
func (r *woPatchResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state woPatchModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.api.call("GET", state.ID.ValueString(), nil)
	if err == errNotFound {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("GET failed", err.Error())
		return
	}
	state.Name = types.StringValue(got["name"].(string))
	if auth, ok := got["authentication"].(map[string]any); ok && state.Authentication != nil {
		state.Authentication.Mechanism = types.StringValue(auth["mechanism"].(string))
		if username, ok := auth["username"].(string); ok {
			state.Authentication.Username = types.StringValue(username)
		}
	}
	if dbx, ok := got["databricks"].(map[string]any); ok && state.Databricks != nil {
		state.Databricks.Workspace = types.StringValue(dbx["workspace"].(string))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *woPatchResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state woPatchModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.api.call("DELETE", state.ID.ValueString(), nil); err != nil {
		resp.Diagnostics.AddError("DELETE failed", err.Error())
	}
}
