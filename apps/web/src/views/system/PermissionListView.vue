<template>
  <div>
    <PageHeader title="权限目录" description="维护 API、菜单、按钮与字段权限码；系统权限受保护不可修改。">
      <el-button v-if="canWrite" type="primary" @click="openCreate">新建权限</el-button>
    </PageHeader>

    <el-card shadow="never">
      <el-table v-loading="loading" :data="permissions" border stripe>
        <el-table-column prop="code" label="权限码" min-width="220" />
        <el-table-column prop="name" label="名称" min-width="160" />
        <el-table-column prop="module" label="模块" width="120" />
        <el-table-column prop="type" label="类型" width="100">
          <template #default="{ row }">{{ typeLabel(row.type) }}</template>
        </el-table-column>
        <el-table-column prop="is_system" label="系统权限" width="100">
          <template #default="{ row }">
            <el-tag v-if="row.is_system" type="warning" size="small">是</el-tag>
            <span v-else>-</span>
          </template>
        </el-table-column>
        <el-table-column prop="description" label="说明" min-width="180" />
        <el-table-column v-if="canWrite" label="操作" width="160" fixed="right">
          <template #default="{ row }">
            <template v-if="!row.is_system">
              <el-button link type="primary" @click="openEdit(row)">编辑</el-button>
              <el-button link type="danger" @click="removePermission(row)">删除</el-button>
            </template>
            <span v-else class="muted">系统保护</span>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-dialog v-model="dialogVisible" :title="editingCode ? '编辑权限' : '新建权限'" width="520px">
      <el-form :model="form" label-width="90px">
        <el-form-item label="权限码" required>
          <el-input
            v-model="form.code"
            :disabled="Boolean(editingCode)"
            placeholder="例如 custom.report.read"
          />
        </el-form-item>
        <el-form-item label="名称" required>
          <el-input v-model="form.name" placeholder="例如 查看报表" />
        </el-form-item>
        <el-form-item label="模块" required>
          <el-input v-model="form.module" placeholder="例如 custom" />
        </el-form-item>
        <el-form-item label="类型">
          <el-select v-model="form.type" style="width: 100%">
            <el-option v-for="item in permissionTypes" :key="item.value" :label="item.label" :value="item.value" />
          </el-select>
        </el-form-item>
        <el-form-item label="说明">
          <el-input v-model="form.description" type="textarea" :rows="2" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="submit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { PageHeader } from '@mlf-erp/ui'
import { systemApi, type Permission } from '@mlf-erp/sdk'
import { useAuthStore } from '@/stores/auth'

const authStore = useAuthStore()
const canWrite = computed(() => authStore.hasPermission('system.permission.write'))

const permissions = ref<Permission[]>([])
const loading = ref(false)
const saving = ref(false)
const dialogVisible = ref(false)
const editingCode = ref('')
const form = reactive({
  code: '',
  name: '',
  module: '',
  type: 'api',
  description: ''
})

const permissionTypes = [
  { value: 'api', label: 'API' },
  { value: 'menu', label: '菜单' },
  { value: 'button', label: '按钮' },
  { value: 'field', label: '字段' }
]

function typeLabel(type: string): string {
  return permissionTypes.find((item) => item.value === type)?.label ?? type
}

async function loadPermissions() {
  loading.value = true
  try {
    permissions.value = await systemApi.permissions.list()
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '加载权限目录失败')
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editingCode.value = ''
  Object.assign(form, { code: '', name: '', module: '', type: 'api', description: '' })
  dialogVisible.value = true
}

function openEdit(permission: Permission) {
  editingCode.value = permission.code
  Object.assign(form, {
    code: permission.code,
    name: permission.name,
    module: permission.module,
    type: permission.type,
    description: permission.description
  })
  dialogVisible.value = true
}

async function submit() {
  if (!editingCode.value && !form.code.trim()) {
    ElMessage.warning('权限码不能为空')
    return
  }
  if (!form.name.trim() || !form.module.trim()) {
    ElMessage.warning('名称和模块不能为空')
    return
  }
  saving.value = true
  try {
    if (editingCode.value) {
      await systemApi.permissions.update(editingCode.value, {
        name: form.name.trim(),
        module: form.module.trim(),
        type: form.type,
        description: form.description.trim()
      })
      ElMessage.success('权限已更新')
    } else {
      await systemApi.permissions.create({
        code: form.code.trim(),
        name: form.name.trim(),
        module: form.module.trim(),
        type: form.type,
        description: form.description.trim()
      })
      ElMessage.success('权限已创建')
    }
    dialogVisible.value = false
    await loadPermissions()
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '保存权限失败')
  } finally {
    saving.value = false
  }
}

async function removePermission(permission: Permission) {
  try {
    await ElMessageBox.confirm(`确认删除权限 ${permission.code}？`, '删除权限', { type: 'warning' })
  } catch {
    return
  }
  try {
    await systemApi.permissions.remove(permission.code)
    ElMessage.success('权限已删除')
    await loadPermissions()
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : '删除权限失败')
  }
}

onMounted(loadPermissions)
</script>

<style scoped>
.muted {
  color: #94a3b8;
  font-size: 12px;
}
</style>
