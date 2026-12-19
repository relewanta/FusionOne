package r1profile

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"remnawave-fusion/internal/httputil"
)

type adminBypassPackageDTO struct {
 Hide bool `json:"hide,omitempty"`
	ID string `json:"id"`
	Name string `json:"name"`
	TrafficBytes int64 `json:"traffic_bytes"`
	Price float64 `json:"price"`
	IsActive bool `json:"is_active"`
	Revision string `json:"revision"`
	ExpectedRevision string `json:"expected_revision"`
}

func (s *CanonicalIngress) adminBypass(w http.ResponseWriter,r *http.Request) {
	db:=s.security.DB()
	if r.Method==http.MethodGet {
		var enabled bool; var raw []byte; var rev int64
		if err:=db.QueryRowContext(r.Context(),`SELECT enabled,squad_uuids,revision FROM bypass_admin_config WHERE singleton`).Scan(&enabled,&raw,&rev); err!=nil { unavailable(w); return }
		var squads []string
		if json.Unmarshal(raw,&squads)!=nil { unavailable(w); return }
		rows,err:=db.QueryContext(r.Context(),`SELECT p.id::text,e.name,p.bytes,p.price_minor,p.sale_state,p.revision FROM bypass_packages p JOIN bypass_package_editor_fields e ON e.package_id=p.id ORDER BY p.bytes,p.id`)
		if err!=nil { unavailable(w); return }; defer rows.Close()
		packages:=make([]adminBypassPackageDTO,0)
		for rows.Next() { var p adminBypassPackageDTO; var minor,revision int64; var state string; if err=rows.Scan(&p.ID,&p.Name,&p.TrafficBytes,&minor,&state,&revision);err!=nil { unavailable(w);return }; p.Price=float64(minor)/100;p.IsActive=state=="available";p.Revision=strconv.FormatInt(revision,10);packages=append(packages,p) }
		if rows.Err()!=nil { unavailable(w);return }
		httputil.RespondJSON(w,200,map[string]any{"config":map[string]any{"enabled":enabled,"squad_ids":squads,"revision":strconv.FormatInt(rev,10)},"packages":packages}); return
	}
	if r.Method!=http.MethodPost { w.Header().Set("Allow","GET, POST");httputil.RespondError(w,405,"method_not_allowed");return }
	var req struct { Enabled bool `json:"enabled"`; SquadIDs []string `json:"squad_ids"`; ExpectedRevision string `json:"expected_revision"` }
	if decodeRuntimeJSONFromRequest(w,r,16<<10,&req)!=nil || len(req.SquadIDs)>100 || (req.Enabled&&len(req.SquadIDs)==0) || !validBypassSquads(r.Context(),s.security.DB(),req.SquadIDs) { httputil.RespondError(w,400,"invalid_bypass_configuration");return }
	expected,err:=strconv.ParseInt(req.ExpectedRevision,10,64);if err!=nil||expected<1 { httputil.RespondError(w,400,"invalid_bypass_revision");return }
	tx,err:=db.BeginTx(r.Context(),nil);if err!=nil { unavailable(w);return };defer tx.Rollback()
	if err=authorizeCanonicalOwner(r.Context(),tx);err!=nil { httputil.RespondError(w,403,"forbidden");return }
	var oldEnabled bool;var oldRaw []byte;var revision int64
	if err=tx.QueryRowContext(r.Context(),`SELECT enabled,squad_uuids,revision FROM bypass_admin_config WHERE singleton FOR UPDATE`).Scan(&oldEnabled,&oldRaw,&revision);err!=nil { unavailable(w);return }
	if revision!=expected { httputil.RespondError(w,409,"bypass_revision_conflict");return }
	var oldSquads []string;if json.Unmarshal(oldRaw,&oldSquads)!=nil { unavailable(w);return }
	if !sameUUIDs(oldSquads,req.SquadIDs) {
		var available bool
		if err=tx.QueryRowContext(r.Context(),`SELECT EXISTS(SELECT 1 FROM bypass_packages WHERE sale_state='available')`).Scan(&available);err!=nil { unavailable(w);return }
		if available { httputil.RespondError(w,409,"pause_bypass_packages_before_changing_squads");return }
	}
	raw,_:=json.Marshal(req.SquadIDs)
	if _,err=tx.ExecContext(r.Context(),`UPDATE bypass_admin_config SET enabled=$1,squad_uuids=$2,revision=revision+1 WHERE singleton`,req.Enabled,string(raw));err!=nil { unavailable(w);return }
	if !sameUUIDs(oldSquads,req.SquadIDs) { if _,err=tx.ExecContext(r.Context(),`UPDATE bypass_packages SET squad_uuids=$1,revision=revision+1 WHERE sale_state<>'available'`,string(raw));err!=nil { unavailable(w);return } }
	if err=writeCanonicalAdminAudit(r.Context(),tx,"bypass_config_update",map[string]any{"enabled":req.Enabled,"squad_count":len(req.SquadIDs),"revision":revision+1});err!=nil { unavailable(w);return }
	if err=tx.Commit();err!=nil { unavailable(w);return }
	httputil.RespondJSON(w,200,map[string]any{"success":true,"config":map[string]any{"enabled":req.Enabled,"squad_ids":req.SquadIDs,"revision":strconv.FormatInt(revision+1,10)}})
}

func (s *CanonicalIngress) adminBypassPackage(w http.ResponseWriter,r *http.Request) {
	if r.Method!=http.MethodPut { w.Header().Set("Allow","PUT");httputil.RespondError(w,405,"method_not_allowed");return }
	idText:=r.PathValue("id");id,parseErr:=uuid.Parse(idText);if parseErr!=nil||id==uuid.Nil||id.String()!=idText { httputil.RespondError(w,400,"invalid_package_id");return }
	var req adminBypassPackageDTO
	if decodeRuntimeJSONFromRequest(w,r,8192,&req)!=nil||strings.TrimSpace(req.Name)==""||len([]rune(strings.TrimSpace(req.Name)))>100||req.TrafficBytes<1||req.TrafficBytes>1_000_000_000_000_000||!validCanonicalMoney(req.Price,true) { httputil.RespondError(w,400,"invalid_bypass_package");return }
	if req.IsActive { httputil.RespondError(w,409,"bypass_package_requires_guarded_publication");return }
	minor:=tariffMinor(req.Price);expected:=int64(0);if req.ExpectedRevision!="new" { var err error;expected,err=strconv.ParseInt(req.ExpectedRevision,10,64);if err!=nil||expected<1 { httputil.RespondError(w,400,"invalid_package_revision");return } }
	tx,err:=s.security.DB().BeginTx(r.Context(),nil);if err!=nil { unavailable(w);return };defer tx.Rollback()
	if err=authorizeCanonicalOwner(r.Context(),tx);err!=nil { httputil.RespondError(w,403,"forbidden");return }
	var squads []byte
	if err=tx.QueryRowContext(r.Context(),`SELECT squad_uuids FROM bypass_admin_config WHERE singleton`).Scan(&squads);err!=nil { unavailable(w);return }
	var state string;var revision int64
	err=tx.QueryRowContext(r.Context(),`SELECT sale_state,revision FROM bypass_packages WHERE id=$1 FOR UPDATE`,id).Scan(&state,&revision)
	if errors.Is(err,sql.ErrNoRows) {
		if req.ExpectedRevision!="new" { httputil.RespondError(w,404,"bypass_package_not_found");return }
		if _,err=tx.ExecContext(r.Context(),`INSERT INTO bypass_packages(id,bytes,price_minor,currency,sale_state,revision,rounding_policy,psp_minimum_minor,squad_uuids) VALUES($1,$2,$3,'RUB','draft',1,'half_up',100,$4)`,id,req.TrafficBytes,minor,string(squads));err!=nil { unavailable(w);return }
		if _,err=tx.ExecContext(r.Context(),`INSERT INTO bypass_package_editor_fields(package_id,name) VALUES($1,$2)`,id,strings.TrimSpace(req.Name));err!=nil { unavailable(w);return }
		revision=1;state="draft"
	} else if err!=nil { unavailable(w);return } else {
		if expected!=revision { httputil.RespondError(w,409,"bypass_package_revision_conflict");return }
		if req.Hide && state=="available" {
   if _,err=tx.ExecContext(r.Context(),`UPDATE bypass_packages SET sale_state='paused',revision=revision+1 WHERE id=$1`,id);err!=nil { unavailable(w);return }
   if err=writeCanonicalAdminAudit(r.Context(),tx,"bypass_package_hidden",map[string]any{"package_id":id.String(),"revision":revision+1});err!=nil { unavailable(w);return }
   if err=tx.Commit();err!=nil { unavailable(w);return }
   w.WriteHeader(http.StatusNoContent);return
  }
  if state=="available" { httputil.RespondError(w,409,"pause_bypass_package_before_edit");return }
		if _,err=tx.ExecContext(r.Context(),`UPDATE bypass_packages SET bytes=$2,price_minor=$3,revision=revision+1,squad_uuids=$4 WHERE id=$1`,id,req.TrafficBytes,minor,string(squads));err!=nil { unavailable(w);return }
		if _,err=tx.ExecContext(r.Context(),`UPDATE bypass_package_editor_fields SET name=$2 WHERE package_id=$1`,id,strings.TrimSpace(req.Name));err!=nil { unavailable(w);return }
		revision++
	}
	if err=writeCanonicalAdminAudit(r.Context(),tx,"bypass_package_update",map[string]any{"package_id":id.String(),"revision":revision,"state":state});err!=nil { unavailable(w);return }
	if err=tx.Commit();err!=nil { unavailable(w);return }
	req.ID,req.Revision,req.IsActive=id.String(),strconv.FormatInt(revision,10),false
	httputil.RespondJSON(w,200,req)
}

func validBypassSquads(ctx context.Context,db *sql.DB,ids []string) bool {
	seen:=map[string]bool{};for _,raw:=range ids { id,err:=uuid.Parse(raw);if err!=nil||id==uuid.Nil||seen[id.String()] { return false };seen[id.String()]=true }
	var raw []byte
	if err:=db.QueryRowContext(ctx,`SELECT ordinary_policy FROM product_policy WHERE singleton`).Scan(&raw);err!=nil{return false}
	var ordinary struct { Squads []string `json:"squad_uuids"` }
	if json.Unmarshal(raw,&ordinary)!=nil{return false}
	for _,direct:=range ordinary.Squads { for _,bypass:=range ids { d,e1:=uuid.Parse(direct);b,e2:=uuid.Parse(bypass);if e1!=nil||e2!=nil||d==b{return false} } }
	// Cross-check the ordinary R1 product policy; bypass and direct routes may
	// share nodes but never the same panel inbounds.
	return len(ids)>0||len(ordinary.Squads)==0
}

func sameUUIDs(a,b []string) bool { if len(a)!=len(b){return false};m:=map[string]int{};for _,v:=range a{m[v]++};for _,v:=range b{m[v]--;if m[v]<0{return false}};for _,n:=range m{if n!=0{return false}};return true }
