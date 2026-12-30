import { api } from './client'

// Stage 4E permission codes:
// system.permission.read / system.permission.write
// system.field_policy.read / system.field_policy.write
// system.data_scope.read / system.data_scope.write

export interface Paged<T> {
  items: T[]
  total: number
}

export interface SystemUser {
  id: string
  tenant_id: string
  org_id: string
  username: string
  display_name: string
  email: string
  status: string
  is_super_admin: boolean
  last_login_at?: string
  created_at: string
  updated_at: string
}

export interface SystemRole {
  id: string
  tenant_id: string
  code: string
  name: string
  is_system: boolean
  permissions: string[]
  created_at: string
}

export interface Permission {
  code: string
  name: string
  module: string
  type: string
  description: string
  is_system: boolean
}

export interface CreatePermissionInput {
  code: string
  name: string
  module: string
  type?: string
  description?: string
}

export interface UpdatePermissionInput {
  name: string
  module: string
  type?: string
  description?: string
}

export interface RolePermissionMatrix {
  roles: SystemRole[]
  permissions: Permission[]
}

export type PermissionSubjectType = 'role' | 'user' | 'org'
export type FieldPolicyReadMode = 'allow' | 'mask' | 'deny'
export type DataScope = 'all' | 'company' | 'dept' | 'self'

export interface FieldCatalogItem {
  resource: string
  field: string
  module: string
  label: string
  default_read_mode: FieldPolicyReadMode
  default_write_allowed: boolean
}

export interface FieldPolicy {
  id: string
  subject_type: PermissionSubjectType
  subject_id: string
  subject_code: string
  subject_name: string
  resource: string
  field: string
  read_mode: FieldPolicyReadMode
  write_allowed: boolean
  updated_at: string
}

export interface UpsertFieldPolicyInput {
  subject_type: PermissionSubjectType
  subject_id: string
  resource: string
  field: string
  read_mode: FieldPolicyReadMode
  write_allowed: boolean
}

export interface DataScopeRule {
  subject_type: PermissionSubjectType
  subject_id: string
  subject_code: string
  subject_name: string
  data_scope: DataScope
  updated_at: string
}

export interface UpsertDataScopeRuleInput {
  subject_type: PermissionSubjectType
  subject_id: string
  data_scope: DataScope
}

export interface DataScopePreviewRequest {
  subject_type: PermissionSubjectType
  subject_id: string
  data_scope: DataScope
}

export interface DataScopePreviewUser {
  user_id: string
  username: string
  display_name: string
  org_id: string
  current_scope: DataScope
  current_source: string
  preview_scope: DataScope
  preview_source: string
}

export interface DataScopePreview {
  subject_type: PermissionSubjectType
  subject_id: string
  data_scope: DataScope
  affected_users: DataScopePreviewUser[]
  total: number
}

export interface DataScopeEffectiveOrganization {
  id: string
  code: string
  name: string
  type: string
  path: string
}

export interface SubjectRoleOption {
  id: string
  code: string
  name: string
}

export interface SubjectUserOption {
  id: string
  username: string
  display_name: string
  org_id: string
}

export interface SubjectOrgOption {
  id: string
  parent_id: string
  code: string
  name: string
  type: string
}

export interface PermissionSubjects {
  roles: SubjectRoleOption[]
  users: SubjectUserOption[]
  organizations: SubjectOrgOption[]
}

export interface DataScopeUserEffective {
  user_id: string
  username: string
  display_name: string
  org_id: string
  primary_org_id: string
  primary_org: DataScopeEffectiveOrganization | null
  roles: string[]
  is_super_admin: boolean
  effective_scope: DataScope
  effective_source: string
  accessible_organizations: DataScopeEffectiveOrganization[]
}

export interface Organization {
  id: string
  tenant_id: string
  parent_id: string
  type: string
  code: string
  name: string
  path: string
  status: string
  created_at: string
  updated_at: string
  children?: Organization[]
}

export interface CodeRule {
  id: string
  tenant_id: string
  entity: string
  prefix: string
  date_pattern: string
  separator: string
  sequence_length: number
  current_value: number
  reset_policy: string
  last_reset_date?: string
  status: string
  created_at: string
  updated_at: string
}

export interface CodeRuleInput {
  entity: string
  prefix: string
  date_pattern: string
  separator: string
  sequence_length: number
  reset_policy: string
  status: string
}

export interface AuditLog {
  id: string
  tenant_id: string
  org_id: string
  user_id: string
  action: string
  resource_type: string
  resource_id: string
  request_id: string
  ip: string
  user_agent: string
  before_data: unknown
  after_data: unknown
  created_at: string
}

export interface CreateUserInput {
  username: string
  display_name: string
  email?: string
  password: string
  org_id?: string
  is_super_admin?: boolean
  role_ids?: string[]
}

export interface UpdateUserInput {
  display_name?: string
  email?: string
  org_id?: string
  status?: string
  is_super_admin?: boolean
  password?: string
}

export interface CreateRoleInput {
  code: string
  name: string
}

export interface UpdateRoleInput {
  code: string
  name: string
}

export interface CreateOrgInput {
  parent_id?: string
  type?: string
  code: string
  name: string
}

export interface UpdateOrgInput {
  parent_id?: string
  type?: string
  code: string
  name: string
  status?: string
}

function queryString(params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') {
      search.set(key, String(value))
    }
  }
  const query = search.toString()
  return query ? `?${query}` : ''
}

export const systemApi = {
  users: {
    list(params: { keyword?: string; page?: number; page_size?: number } = {}): Promise<Paged<SystemUser>> {
      return api.get<Paged<SystemUser>>(`/system/users${queryString(params)}`)
    },
    create(input: CreateUserInput): Promise<SystemUser> {
      return api.post<SystemUser>('/system/users', input)
    },
    update(id: string, input: UpdateUserInput): Promise<SystemUser> {
      return api.put<SystemUser>(`/system/users/${id}`, input)
    },
    remove(id: string): Promise<{ id: string; status: string }> {
      return api.delete<{ id: string; status: string }>(`/system/users/${id}`)
    },
    getRoles(id: string): Promise<{ user_id: string; role_ids: string[] }> {
      return api.get<{ user_id: string; role_ids: string[] }>(`/system/users/${id}/roles`)
    },
    setRoles(id: string, roleIds: string[]): Promise<{ user_id: string; role_ids: string[] }> {
      return api.post<{ user_id: string; role_ids: string[] }>(`/system/users/${id}/roles`, {
        role_ids: roleIds
      })
    }
  },
  roles: {
    list(): Promise<SystemRole[]> {
      return api.get<SystemRole[]>('/system/roles')
    },
    create(input: CreateRoleInput): Promise<SystemRole> {
      return api.post<SystemRole>('/system/roles', input)
    },
    update(id: string, input: UpdateRoleInput): Promise<SystemRole> {
      return api.put<SystemRole>(`/system/roles/${id}`, input)
    },
    remove(id: string): Promise<{ id: string; deleted: boolean }> {
      return api.delete<{ id: string; deleted: boolean }>(`/system/roles/${id}`)
    },
    setPermissions(id: string, permissionCodes: string[]): Promise<{ role_id: string; permission_codes: string[] }> {
      return api.put<{ role_id: string; permission_codes: string[] }>(`/system/roles/${id}/permissions`, {
        permission_codes: permissionCodes
      })
    }
  },
  rolePermissionMatrix(): Promise<RolePermissionMatrix> {
    return api.get<RolePermissionMatrix>('/system/role-permission-matrix')
  },
  permissions: {
    list(): Promise<Permission[]> {
      return api.get<Permission[]>('/system/permissions')
    },
    create(input: CreatePermissionInput): Promise<Permission> {
      return api.post<Permission>('/system/permissions', input)
    },
    update(code: string, input: UpdatePermissionInput): Promise<Permission> {
      return api.put<Permission>(`/system/permissions/${encodeURIComponent(code)}`, input)
    },
    remove(code: string): Promise<{ code: string; deleted: boolean }> {
      return api.delete<{ code: string; deleted: boolean }>(`/system/permissions/${encodeURIComponent(code)}`)
    }
  },
  permissionSubjects(): Promise<PermissionSubjects> {
    return api.get<PermissionSubjects>('/system/permission-subjects')
  },
  fieldPolicies: {
    catalog(): Promise<FieldCatalogItem[]> {
      return api.get<FieldCatalogItem[]>('/system/field-policies/catalog')
    },
    list(): Promise<FieldPolicy[]> {
      return api.get<FieldPolicy[]>('/system/field-policies')
    },
    upsert(input: UpsertFieldPolicyInput): Promise<FieldPolicy> {
      return api.put<FieldPolicy>('/system/field-policies', input)
    },
    remove(id: string): Promise<{ id: string; deleted: boolean }> {
      return api.delete<{ id: string; deleted: boolean }>(`/system/field-policies/${id}`)
    }
  },
  dataScope: {
    rules(): Promise<DataScopeRule[]> {
      return api.get<DataScopeRule[]>('/system/data-scope/rules')
    },
    upsertRule(input: UpsertDataScopeRuleInput): Promise<DataScopeRule> {
      return api.put<DataScopeRule>('/system/data-scope/rules', input)
    },
    removeRule(subjectType: PermissionSubjectType, subjectId: string): Promise<{ deleted: boolean }> {
      return api.delete<{ deleted: boolean }>(
        `/system/data-scope/rules/${subjectType}/${encodeURIComponent(subjectId)}`
      )
    },
    preview(input: DataScopePreviewRequest): Promise<DataScopePreview> {
      return api.post<DataScopePreview>('/system/data-scope/preview', input)
    },
    userEffective(userId: string): Promise<DataScopeUserEffective> {
      return api.get<DataScopeUserEffective>(`/system/data-scope/users/${encodeURIComponent(userId)}`)
    }
  },
  orgs: {
    list(): Promise<Organization[]> {
      return api.get<Organization[]>('/system/orgs')
    },
    create(input: CreateOrgInput): Promise<Organization> {
      return api.post<Organization>('/system/orgs', input)
    },
    update(id: string, input: UpdateOrgInput): Promise<Organization> {
      return api.put<Organization>(`/system/orgs/${id}`, input)
    },
    remove(id: string): Promise<{ id: string; deleted: boolean }> {
      return api.delete<{ id: string; deleted: boolean }>(`/system/orgs/${id}`)
    }
  },
  auditLogs: {
    list(params: { page?: number; page_size?: number } = {}): Promise<Paged<AuditLog>> {
      return api.get<Paged<AuditLog>>(`/system/audit-logs${queryString(params)}`)
    }
  },
  codeRules: {
    list(): Promise<CodeRule[]> {
      return api.get<CodeRule[]>('/system/code-rules')
    },
    create(input: CodeRuleInput): Promise<CodeRule> {
      return api.post<CodeRule>('/system/code-rules', input)
    },
    update(id: string, input: CodeRuleInput): Promise<CodeRule> {
      return api.put<CodeRule>(`/system/code-rules/${id}`, input)
    }
  }
}
