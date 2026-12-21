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

// woPutResource models a resource that updates with PUT, such as
// mongodbatlas_metric_integration. One root wo_version covers every secret:
// a root attribute, a nested object and each list element. Every create and
// update sends every secret from config; the version only triggers a plan.
type woPutResource struct {
	api *fakeAPI
}

type woPutModel struct {
	ID        types.String  `tfsdk:"id"`
	Name      types.String  `tfsdk:"name"`
	APIKeyWo  types.String  `tfsdk:"api_key_wo"`
	OAuth     *woPutOAuth   `tfsdk:"oauth"`
	Headers   []woPutHeader `tfsdk:"headers"`
	WoVersion types.Int64   `tfsdk:"wo_version"`
}

type woPutOAuth struct {
	ClientID       types.String `tfsdk:"client_id"`
	ClientSecretWo types.String `tfsdk:"client_secret_wo"`
}

type woPutHeader struct {
	Name    types.String `tfsdk:"name"`
	ValueWo types.String `tfsdk:"value_wo"`
}

func NewWoPutResource() resource.Resource { return &woPutResource{} }

func (r *woPutResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_wo_put"
}

// rootWoVersion is the validator every write-only attribute of a PUT resource
// shares, wherever it is nested.
func rootWoVersion() []validator.String {
	return []validator.String{stringvalidator.AlsoRequires(path.MatchRoot("wo_version"))}
}

func writeOnlyString(validators []validator.String) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true, Validators: validators}
}

func (r *woPutResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name":       schema.StringAttribute{Required: true},
			"api_key_wo": writeOnlyString(rootWoVersion()),
			"oauth": schema.SingleNestedAttribute{
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"client_id":        schema.StringAttribute{Required: true},
					"client_secret_wo": writeOnlyString(rootWoVersion()),
				},
			},
			"headers": schema.ListNestedAttribute{
				Optional: true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"name":     schema.StringAttribute{Required: true},
						"value_wo": writeOnlyString(rootWoVersion()),
					},
				},
			},
			"wo_version": schema.Int64Attribute{Optional: true},
		},
	}
}

func (r *woPutResource) Configure(_ context.Context, _ resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	api, err := newFakeAPI()
	if err != nil {
		resp.Diagnostics.AddError("Fake API not configured", err.Error())
		return
	}
	r.api = api
}

// putBody takes non-secret values from the plan and every secret from config,
// matching list elements by index. Terraform nulls write-only values in the
// plan, so config is the only place they exist.
func putBody(plan, config *woPutModel) map[string]any {
	body := map[string]any{"name": plan.Name.ValueString()}
	if !config.APIKeyWo.IsNull() {
		body["api_key"] = config.APIKeyWo.ValueString()
	}
	if plan.OAuth != nil {
		oauth := map[string]any{"client_id": plan.OAuth.ClientID.ValueString()}
		if config.OAuth != nil && !config.OAuth.ClientSecretWo.IsNull() {
			oauth["client_secret"] = config.OAuth.ClientSecretWo.ValueString()
		}
		body["oauth"] = oauth
	}
	if plan.Headers != nil {
		headers := make([]any, len(plan.Headers))
		for i, h := range plan.Headers {
			header := map[string]any{"name": h.Name.ValueString()}
			if i < len(config.Headers) && !config.Headers[i].ValueWo.IsNull() {
				header["value"] = config.Headers[i].ValueWo.ValueString()
			}
			headers[i] = header
		}
		body["headers"] = headers
	}
	return body
}

// nullPutWriteOnly clears every write-only value before state is set.
func nullPutWriteOnly(m *woPutModel) {
	m.APIKeyWo = types.StringNull()
	if m.OAuth != nil {
		m.OAuth.ClientSecretWo = types.StringNull()
	}
	for i := range m.Headers {
		m.Headers[i].ValueWo = types.StringNull()
	}
}

func (r *woPutResource) write(ctx context.Context, method string, plan, config *woPutModel) error {
	if plan.ID.IsUnknown() || plan.ID.IsNull() {
		plan.ID = types.StringValue("put-" + plan.Name.ValueString())
	}
	_, err := r.api.call(method, plan.ID.ValueString(), putBody(plan, config))
	nullPutWriteOnly(plan)
	return err
}

func (r *woPutResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config woPutModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, "POST", &plan, &config); err != nil {
		resp.Diagnostics.AddError("POST failed", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *woPutResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, config woPutModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, "PUT", &plan, &config); err != nil {
		resp.Diagnostics.AddError("PUT failed", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read refreshes the non-secret values from the API, so a reordered or
// changed response shows up as drift. Versions and write-only values never
// come from the API.
func (r *woPutResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state woPutModel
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
	if oauth, ok := got["oauth"].(map[string]any); ok && state.OAuth != nil {
		state.OAuth.ClientID = types.StringValue(oauth["client_id"].(string))
	}
	if headers, ok := got["headers"].([]any); ok {
		state.Headers = make([]woPutHeader, len(headers))
		for i, h := range headers {
			state.Headers[i] = woPutHeader{
				Name:    types.StringValue(h.(map[string]any)["name"].(string)),
				ValueWo: types.StringNull(),
			}
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *woPutResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state woPutModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.api.call("DELETE", state.ID.ValueString(), nil); err != nil {
		resp.Diagnostics.AddError("DELETE failed", err.Error())
	}
}
