// Layout adapted from the Material UI v9.5.0 CRUD dashboard template (MIT).
import { useState, type ReactNode } from "react";
import AccountTreeOutlined from "@mui/icons-material/AccountTreeOutlined";
import DashboardOutlined from "@mui/icons-material/DashboardOutlined";
import LinkOutlined from "@mui/icons-material/LinkOutlined";
import MenuIcon from "@mui/icons-material/Menu";
import {
  AppBar, Box, Container, Drawer, IconButton, Link, List, ListItem,
  ListItemButton, ListItemIcon, ListItemText, Toolbar, Typography, useMediaQuery,
} from "@mui/material";
import { useTheme } from "@mui/material/styles";
import { brand } from "../brand";

const navItems = [
  { href: "#overview", label: "平台概览", icon: DashboardOutlined },
  { href: "#onboarding", label: "应用接入", icon: LinkOutlined },
  { href: "#management", label: "管理范围", icon: AccountTreeOutlined },
];

const sidebarWidth = 232;

export function DashboardLayout({ children }: { children: ReactNode }) {
  const theme = useTheme();
  const isDesktop = useMediaQuery(theme.breakpoints.up("md"));
  const [menuOpen, setMenuOpen] = useState(false);

  return (
    <Box sx={{ minHeight: "100dvh" }}>
      <Link href="#overview" sx={{
        position: "fixed", left: 8, top: 8, p: 1, bgcolor: "background.paper",
        zIndex: (theme) => theme.zIndex.tooltip, transform: "translateY(-200%)",
        "&:focus": { transform: "none" },
      }}>
        跳到主要内容
      </Link>

      <AppBar position="sticky" color="inherit" elevation={0}
        sx={{ borderBottom: 1, borderColor: "divider" }}>
        <Toolbar sx={{ gap: { xs: 1, sm: 2 } }}>
          {!isDesktop && (
            <IconButton edge="start" aria-label="打开导航" aria-expanded={menuOpen}
              onClick={() => setMenuOpen(true)}>
              <MenuIcon />
            </IconButton>
          )}
          <Typography component="span" variant="h6" color="primary">
            {brand.name}
          </Typography>
        </Toolbar>
      </AppBar>

      <Box sx={{ display: "flex", minHeight: "calc(100dvh - 65px)" }}>
        <Drawer
          variant={isDesktop ? "permanent" : "temporary"}
          open={isDesktop || menuOpen}
          onClose={() => setMenuOpen(false)}
          sx={isDesktop ? { width: sidebarWidth, flexShrink: 0 } : undefined}
          slotProps={{
            paper: {
              sx: { width: sidebarWidth, ...(isDesktop && { position: "static", height: "100%" }) },
            },
          }}
        >
          <Box component="nav" aria-label="平台导航" sx={{ px: 1.5, py: 2 }}>
            <List disablePadding>
              {navItems.map(({ href, label, icon: Icon }) => (
                <ListItem key={href} disablePadding>
                  <ListItemButton component="a" href={href} onClick={() => setMenuOpen(false)}
                    sx={{ minHeight: 48, borderRadius: 1 }}>
                    <ListItemIcon sx={{ minWidth: 36 }}><Icon fontSize="small" /></ListItemIcon>
                    <ListItemText primary={label} />
                  </ListItemButton>
                </ListItem>
              ))}
            </List>
          </Box>
        </Drawer>

        <Container component="main" maxWidth="lg"
          sx={{ minWidth: 0, py: { xs: 3, md: 5 }, px: { xs: 2, sm: 3, md: 5 } }}>
          {children}
        </Container>
      </Box>
    </Box>
  );
}
