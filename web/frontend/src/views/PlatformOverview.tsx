import { Box, Button, Divider, Paper, Stack, Typography } from "@mui/material";
import { brand } from "../brand";

const capabilities = [
  { title: "统一登录", text: "内部 Web 应用通过 OpenID Connect 接入，同一员工账号可用于获准的业务应用。" },
  { title: "应用准入", text: "平台按人员、组织和授权来源检查应用准入。业务系统管理自身角色和操作权限。" },
  { title: "组织管理", text: "管理员在履职范围内维护成员、审批和授权。员工账号可使用登录名，邮箱选填。" },
];

const steps = [
  { title: "登记应用", text: "由系统管理员登记应用并配置准确的回调地址。" },
  { title: "接入登录", text: "应用后端接入 OIDC 授权码与 PKCE 流程，并保存客户端凭据。" },
  { title: "校验准入", text: "建立业务会话前确认用户准入，处理撤销事件与对账。" },
];

const sectionStyle = { scrollMarginTop: 84 };

export function PlatformOverview() {
  return (
    <Stack spacing={4}>
      <Box component="section" id="overview" tabIndex={-1} aria-labelledby="overview-title"
        sx={sectionStyle}>
        <Paper variant="outlined" sx={{ p: { xs: 3, sm: 4 } }}>
          <Stack spacing={2} sx={{ alignItems: "flex-start" }}>
            <Typography component="h1" id="overview-title" variant="h4"
              sx={{ fontSize: { xs: "1.75rem", sm: "2.125rem" } }}>
              平台概览
            </Typography>
            <Typography color="text.secondary">{brand.description}</Typography>
            <Button href="#onboarding" variant="contained" disableElevation>查看接入流程</Button>
          </Stack>
        </Paper>

        <Box sx={{
          display: "grid", gridTemplateColumns: { xs: "1fr", sm: "repeat(3, minmax(0, 1fr))" },
          gap: 2, mt: 2,
        }}>
          {capabilities.map(({ title, text }) => (
            <Paper key={title} variant="outlined" sx={{ p: 2.5 }}>
              <Typography component="h2" variant="subtitle1" gutterBottom>
                {title}
              </Typography>
              <Typography variant="body2" color="text.secondary">{text}</Typography>
            </Paper>
          ))}
        </Box>
      </Box>

      <Box component="section" id="onboarding" tabIndex={-1} aria-labelledby="onboarding-title"
        sx={sectionStyle}>
        <Typography component="h2" id="onboarding-title" variant="h6" gutterBottom>应用接入</Typography>
        <Paper variant="outlined" sx={{ px: { xs: 2.5, sm: 3 } }}>
          <Box component="ol" sx={{ m: 0, pl: 3, "& li::marker": { color: "primary.main", fontWeight: 700 } }}>
            {steps.map(({ title, text }, index) => (
              <Box key={title} component="li" sx={{ pl: 0.5, pt: 2 }}>
                <Typography component="h3" variant="subtitle1">{title}</Typography>
                <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5, mb: 2 }}>
                  {text}
                </Typography>
                {index < steps.length - 1 && <Divider />}
              </Box>
            ))}
          </Box>
        </Paper>
      </Box>

      <Box component="section" id="management" tabIndex={-1} aria-labelledby="management-title"
        sx={sectionStyle}>
        <Typography component="h2" id="management-title" variant="h6" gutterBottom>管理范围</Typography>
        <Paper variant="outlined" sx={{ p: { xs: 2.5, sm: 3 } }}>
          <Typography variant="body2" color="text.secondary">
            员工可管理个人资料和组织申请。组织管理员按当前履职范围处理成员、审批和授权。
            应用登记、凭证管理和全局审计由系统管理员负责。
          </Typography>
        </Paper>
      </Box>
    </Stack>
  );
}
