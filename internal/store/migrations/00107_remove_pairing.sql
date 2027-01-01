-- +goose Up
-- Pairing with other VVMDMs is gone, so forget the links and the grant, whose rows hold credentials. The empty tables
-- and the node.id and peer.next_slot settings stay, unread, until a later release drops them.
delete from peer_media_folders;
delete from peer_link;
delete from peer_grant;

-- +goose Down
-- Removed rows are not restored.
select 1;
