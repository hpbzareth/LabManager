const express = require("express");
const http = require("http");
const { Server } = require("socket.io");
const path = require("path");

const app = express();
const server = http.createServer(app);
const io = new Server(server, { cors: { origin: "*" } });

app.use(express.static(path.join(__dirname, "public")));
app.use(express.json());

const clients = new Map();

io.on("connection", (socket) => {
  socket.on("register", (data) => {
    clients.set(socket.id, {
      socketId: socket.id,
      clientId: data.clientId || socket.id,
      hostname: data.hostname || "Unknown",
      ip: data.ip || socket.handshake.address,
      antiTamper: false,
    });
    io.emit("clients:update", Array.from(clients.values()));
  });

  socket.on("anti_tamper:ack", (data) => {
    const client = clients.get(socket.id);
    if (client) {
      client.antiTamper = Boolean(data.enabled);
      io.emit("clients:update", Array.from(clients.values()));
    }
  });

  socket.on("admin:anti_tamper", ({ targetSocketId, enabled }) => {
    if (targetSocketId === "*") {
      io.emit("anti_tamper:toggle", { enabled });
    } else {
      io.to(targetSocketId).emit("anti_tamper:toggle", { enabled });
    }
  });

  socket.on("disconnect", () => {
    if (clients.has(socket.id)) {
      clients.delete(socket.id);
      io.emit("clients:update", Array.from(clients.values()));
    }
  });
});

process.on("SIGINT", () => process.exit(0));

server.listen(3000, "0.0.0.0", () => {
  console.log("LabManager Server running on http://0.0.0.0:3000");
});
